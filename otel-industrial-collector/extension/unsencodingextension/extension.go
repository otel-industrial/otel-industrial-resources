// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package unsencodingextension

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

const (
	attrPrefix   = "industrial.facility."
	attrTag      = "uns.tag"
	scopeName    = "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/extension/unsencodingextension"
	fieldValue   = "value"
	fieldTimeMS  = "timestamp_ms"
	tagSeparator = "."
)

var errNoTopic = errors.New("message has no MQTT topic")

// topicKey is the message metadata key that carries the MQTT topic. The MQTT
// receiver sets it.
const topicKey = "mqtt.topic"

// messageTopic returns the MQTT topic from the message decode options, or "".
func messageTopic(opts []encoding.MessageDecodeOption) (string, error) {
	cfg, err := encoding.NewDecodeConfig(opts...)
	if err != nil {
		return "", err
	}
	if v := cfg.MessageMetadata.Get(topicKey); len(v) > 0 {
		return v[0], nil
	}
	return "", nil
}

type unsExtension struct {
	component.StartFunc
	component.ShutdownFunc
	config *Config
}

// split maps the leading topic levels onto the configured hierarchy and joins
// the rest into the tag name. A topic shorter than the hierarchy keeps its
// last level as the tag; a topic that is exactly the hierarchy has no tag.
func (e *unsExtension) split(opts []encoding.MessageDecodeOption) (pcommon.Resource, string, error) {
	topic, err := messageTopic(opts)
	if err != nil {
		return pcommon.Resource{}, "", err
	}
	if topic == "" {
		return pcommon.Resource{}, "", errNoTopic
	}
	parts := strings.Split(topic, "/")
	if len(parts) == len(e.config.Levels) {
		return pcommon.Resource{}, "", fmt.Errorf("topic %q has no tag level", topic)
	}
	n := min(len(e.config.Levels), len(parts)-1)
	res := pcommon.NewResource()
	for i := 0; i < n; i++ {
		res.Attributes().PutStr(attrPrefix+e.config.Levels[i], parts[i])
	}
	return res, strings.Join(parts[n:], tagSeparator), nil
}

// DecodeMetrics turns a numeric or boolean payload, a {"value": ...} object,
// or an object of numeric fields into gauges named after the tag.
func (e *unsExtension) DecodeMetrics(_ context.Context, payload []byte, opts ...encoding.MessageDecodeOption) (pmetric.Metrics, error) {
	res, tag, err := e.split(opts)
	if err != nil {
		return pmetric.Metrics{}, err
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return pmetric.Metrics{}, fmt.Errorf("decode UNS payload: %w", err)
	}

	m := pmetric.NewMetrics()
	rm := m.ResourceMetrics().AppendEmpty()
	res.CopyTo(rm.Resource())
	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(scopeName)
	ts := pcommon.NewTimestampFromTime(time.Now())

	add := func(name string, val float64) {
		g := sm.Metrics().AppendEmpty()
		g.SetName(name)
		dp := g.SetEmptyGauge().DataPoints().AppendEmpty()
		dp.SetTimestamp(ts)
		dp.SetDoubleValue(val)
	}

	obj, isObj := v.(map[string]any)
	if !isObj {
		f, ok := number(v)
		if !ok {
			return pmetric.Metrics{}, fmt.Errorf("UNS payload for %q is not numeric", tag)
		}
		add(tag, f)
		return m, nil
	}

	if raw, ok := obj[fieldTimeMS]; ok {
		ms, ok := raw.(json.Number)
		if !ok {
			return pmetric.Metrics{}, fmt.Errorf("%s must be a number", fieldTimeMS)
		}
		i, err := ms.Int64()
		if err != nil {
			return pmetric.Metrics{}, fmt.Errorf("%s: %w", fieldTimeMS, err)
		}
		ts = pcommon.NewTimestampFromTime(time.UnixMilli(i))
	}
	if raw, ok := obj[fieldValue]; ok {
		f, ok := number(raw)
		if !ok {
			return pmetric.Metrics{}, fmt.Errorf("%s for %q is not numeric", fieldValue, tag)
		}
		add(tag, f)
		return m, nil
	}

	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == fieldTimeMS {
			continue
		}
		if f, ok := number(obj[k]); ok {
			add(tag+tagSeparator+k, f)
		}
	}
	return m, nil
}

// DecodeLogs turns a payload into one log record. A JSON object or array
// becomes the structured body; anything else becomes a string body.
func (e *unsExtension) DecodeLogs(_ context.Context, payload []byte, opts ...encoding.MessageDecodeOption) (plog.Logs, error) {
	res, tag, err := e.split(opts)
	if err != nil {
		return plog.Logs{}, err
	}
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	res.CopyTo(rl.Resource())
	sl := rl.ScopeLogs().AppendEmpty()
	sl.Scope().SetName(scopeName)
	lr := sl.LogRecords().AppendEmpty()
	lr.SetObservedTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	lr.Attributes().PutStr(attrTag, tag)

	var v any
	if json.Unmarshal(payload, &v) == nil {
		switch v.(type) {
		case map[string]any, []any:
			if lr.Body().FromRaw(v) == nil {
				return ld, nil
			}
		}
	}
	lr.Body().SetStr(string(payload))
	return ld, nil
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}
