package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const firstParty = "example.com/firstparty/"

// mkfiles creates files under dir. A value starting with "@" names a testdata
// file to copy; any other value is the file's content.
func mkfiles(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		data := []byte(content)
		if strings.HasPrefix(content, "@") {
			var err error
			data, err = os.ReadFile(filepath.Join("testdata", content[1:]))
			require.NoError(t, err)
		}
		require.NoError(t, os.WriteFile(p, data, 0o644))
	}
	return dir
}

// lib is a package at rel (slash-separated, "" for the root) in a module.
func lib(modPath, version, modDir, rel string) pkg {
	p := pkg{
		ImportPath: modPath,
		Dir:        modDir,
		Module:     &module{Path: modPath, Version: version, Dir: modDir},
	}
	if rel != "" {
		p.ImportPath += "/" + rel
		p.Dir = filepath.Join(modDir, filepath.FromSlash(rel))
	}
	return p
}

func TestCollect(t *testing.T) {
	root := t.TempDir()
	a := mkfiles(t, filepath.Join(root, "a"), map[string]string{
		"LICENSE":    "@mit.txt",
		"NOTICE":     "Copyright A",
		"license.go": "package a",
		"README.md":  "readme",
	})
	b := mkfiles(t, filepath.Join(root, "b"), map[string]string{
		"LICENSE":                "@apache-2.0.txt",
		"internal/x/LICENSE.txt": "@bsd-3-clause.txt",
		"internal/x/x.go":        "package x",
		"notlinked/LICENSE":      "@unlicense.txt",
		"notlinked/notlinked.go": "package notlinked",
		"internal/x/sub/PATENTS": "Copyright 2020 Example Authors\n",
		"internal/x/sub/sub.go":  "package sub",
		"internal/x/sub/AUTHORS": "not a license file name",
	})
	lru := mkfiles(t, filepath.Join(root, "lru"), map[string]string{"LICENSE": "@mpl-2.0.txt"})
	fork := mkfiles(t, filepath.Join(root, "fork"), map[string]string{"LICENSE": "@mit.txt"})
	local := mkfiles(t, filepath.Join(root, "local"), map[string]string{"COPYING": "@bsd-3-clause.txt"})
	yaml := mkfiles(t, filepath.Join(root, "yaml"), map[string]string{
		"LICENSE":         "@apache-2.0.txt",
		"LICENSE.libyaml": "@mit.txt",
		"NOTICE":          "Copyright yaml",
	})
	fp := mkfiles(t, filepath.Join(root, "fp"), map[string]string{"fp.go": "package fp"})

	pkgs := []pkg{
		{ImportPath: "fmt", Standard: true},
		{ImportPath: "example.com/main", Dir: root, Module: &module{Path: "example.com/main", Main: true}},
		lib(firstParty+"receiver", "v0.1.0", fp, ""),
		lib("example.com/a", "v1.0.0", a, ""),
		lib("example.com/b", "v2.0.0", b, ""),
		lib("example.com/b", "v2.0.0", b, "internal/x"),
		lib("example.com/b", "v2.0.0", b, "internal/x/sub"),
		lib("github.com/Hashi/lru", "v1.0.2", lru, ""),
		{
			ImportPath: "example.com/orig",
			Dir:        fork,
			Module: &module{Path: "example.com/orig", Version: "v1.0.0",
				Replace: &module{Path: "example.com/fork", Version: "v1.1.0", Dir: fork}},
		},
		{
			ImportPath: "example.com/local",
			Dir:        local,
			Module: &module{Path: "example.com/local", Version: "v1.0.0",
				Replace: &module{Path: "../local", Dir: local}},
		},
		lib("go.yaml.in/yaml/v2", "v2.4.5", yaml, ""),
	}

	entries, problems := collect(pkgs, firstParty, testExceptions)
	assert.Empty(t, problems)

	got := map[string]entry{}
	var order []string
	for _, e := range entries {
		got[e.Path] = *e
		order = append(order, e.Path)
	}
	assert.Equal(t, []string{
		"example.com/a", "example.com/b", "example.com/fork", "example.com/local",
		"github.com/Hashi/lru", "go.yaml.in/yaml/v2",
	}, order)

	assert.Equal(t, entry{Path: "example.com/a", Version: "v1.0.0", Dir: a,
		Files:    []string{"LICENSE", "NOTICE"},
		Licenses: []string{"MIT"},
		Source:   "https://proxy.golang.org/example.com/a/@v/v1.0.0.zip"}, got["example.com/a"])
	// Every license or notice file from a linked package's directory up to the
	// module root, and none from a directory with no linked package.
	assert.Equal(t, []string{"LICENSE", "internal/x/LICENSE.txt", "internal/x/sub/PATENTS"}, got["example.com/b"].Files)
	assert.Equal(t, []string{"Apache-2.0", "BSD-3-Clause"}, got["example.com/b"].Licenses)
	// Proxy paths escape upper case.
	assert.Equal(t, "https://proxy.golang.org/github.com/!hashi/lru/@v/v1.0.2.zip", got["github.com/Hashi/lru"].Source)
	assert.Equal(t, []string{"MPL-2.0"}, got["github.com/Hashi/lru"].Licenses)
	// A module replaced by another module version is the replacement.
	assert.Equal(t, "v1.1.0", got["example.com/fork"].Version)
	// A module replaced by a directory has no public version.
	assert.Equal(t, entry{Path: "example.com/local", Version: "local", Dir: local,
		Files: []string{"COPYING"}, Licenses: []string{"BSD-3-Clause"}}, got["example.com/local"])
	// Every license file is kept, not only the first one found.
	assert.Equal(t, []string{"LICENSE", "LICENSE.libyaml", "NOTICE"}, got["go.yaml.in/yaml/v2"].Files)
	assert.Equal(t, []string{"Apache-2.0", "MIT"}, got["go.yaml.in/yaml/v2"].Licenses)
}

func TestCollectProblems(t *testing.T) {
	root := t.TempDir()
	nolicense := mkfiles(t, filepath.Join(root, "nolicense"), map[string]string{"NOTICE": "Copyright N"})
	unknown := mkfiles(t, filepath.Join(root, "unknown"), map[string]string{"LICENSE": "All rights reserved. Ask us first."})
	disallowed := mkfiles(t, filepath.Join(root, "disallowed"), map[string]string{"UNLICENSE": "@unlicense.txt"})
	partial := mkfiles(t, filepath.Join(root, "partial"), map[string]string{
		"sub/LICENSE": "@mit.txt",
		"sub/sub.go":  "package sub",
		"other/o.go":  "package other",
	})
	localMPL := mkfiles(t, filepath.Join(root, "localmpl"), map[string]string{"LICENSE": "@mpl-2.0.txt"})

	pkgs := []pkg{
		lib("example.com/nolicense", "v1.0.0", nolicense, ""),
		lib("example.com/unknown", "v1.0.0", unknown, ""),
		lib("example.com/disallowed", "v1.0.0", disallowed, ""),
		lib("example.com/partial", "v1.0.0", partial, "sub"),
		lib("example.com/partial", "v1.0.0", partial, "other"),
		{
			ImportPath: "example.com/localmpl",
			Dir:        localMPL,
			Module: &module{Path: "example.com/localmpl", Version: "v1.0.0",
				Replace: &module{Path: "../localmpl", Dir: localMPL}},
		},
	}
	_, problems := collect(pkgs, firstParty, testExceptions)
	assert.Equal(t, []string{
		"example.com/disallowed@v1.0.0: UNLICENSE: Unlicense is not on the license allow-list",
		"example.com/localmpl@local: MPL-2.0 needs a public source for the linked version, but this module is replaced by a local directory",
		"example.com/nolicense@v1.0.0: no license file for package example.com/nolicense",
		"example.com/partial@v1.0.0: no license file for package example.com/partial/other",
		"example.com/unknown@v1.0.0: LICENSE: cannot identify the license",
	}, problems)
}

func TestGoEntry(t *testing.T) {
	goroot := mkfiles(t, t.TempDir(), map[string]string{
		"LICENSE":   "@bsd-3-clause.txt",
		"PATENTS":   "Copyright 2020 Example Authors\n",
		"README.md": "readme",
	})
	e, problems := goEntry(goroot, "go1.27.3")
	assert.Empty(t, problems)
	assert.Equal(t, &entry{Path: "go", Version: "go1.27.3", Dir: goroot,
		Files:    []string{"LICENSE", "PATENTS"},
		Licenses: []string{"BSD-3-Clause"},
		Source:   "https://go.dev/dl/go1.27.3.src.tar.gz"}, e)
}

func TestWrite(t *testing.T) {
	root := t.TempDir()
	a := mkfiles(t, filepath.Join(root, "a"), map[string]string{
		"LICENSE":         "@mit.txt",
		"internal/NOTICE": "Copyright A\n",
	})
	entries := []*entry{
		{Path: "go", Version: "go1.27.3", Dir: a, Files: []string{"LICENSE"}, Licenses: []string{"BSD-3-Clause"}, Source: "https://go.dev/dl/go1.27.3.src.tar.gz"},
		{Path: "example.com/a", Version: "v1.0.0", Dir: a, Files: []string{"LICENSE", "internal/NOTICE"}, Licenses: []string{"MIT"}, Source: "https://proxy.golang.org/example.com/a/@v/v1.0.0.zip"},
		{Path: "example.com/local", Version: "local", Dir: a, Files: []string{"LICENSE"}, Licenses: []string{"Apache-2.0", "MIT"}},
	}
	out := filepath.Join(root, "out")
	require.NoError(t, write(out, "otelcol-test linux/arm64", entries))

	mit, err := os.ReadFile(filepath.Join("testdata", "mit.txt"))
	require.NoError(t, err)
	for _, p := range []string{"go@go1.27.3/LICENSE", "example.com/a@v1.0.0/LICENSE", "example.com/local@local/LICENSE"} {
		got, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(p)))
		require.NoError(t, err)
		assert.Equal(t, mit, got, p)
	}
	notice, err := os.ReadFile(filepath.Join(out, "example.com", "a@v1.0.0", "internal", "NOTICE"))
	require.NoError(t, err)
	assert.Equal(t, "Copyright A\n", string(notice))

	index, err := os.ReadFile(filepath.Join(out, "index.txt"))
	require.NoError(t, err)
	assert.Equal(t, `# Third-party software linked into otelcol-test linux/arm64.
#
# Each entry's license and notice files are copied verbatim from its source
# into <module>@<version>/ next to this file. The source column gives where
# the source of that exact version can be obtained, which section 3.2 of
# MPL-2.0 and of EPL-2.0 requires for entries under them. Version "local"
# marks a module replaced by a local directory at build time.
#
# module	version	licenses	source
go	go1.27.3	BSD-3-Clause	https://go.dev/dl/go1.27.3.src.tar.gz
example.com/a	v1.0.0	MIT	https://proxy.golang.org/example.com/a/@v/v1.0.0.zip
`+
		// No source for a local module; the column stays, empty.
		"example.com/local\tlocal\tApache-2.0, MIT\t\n", string(index))

	// No entry has generated files, so the manifest of them is empty.
	manifest, err := os.ReadFile(filepath.Join(out, "generated.sha256"))
	require.NoError(t, err)
	assert.Empty(t, manifest)

	// Never mixes into an existing directory.
	require.Error(t, write(out, "again", entries))
}

// TestListPackages runs the real `go list` on a module that links a local
// dependency through a directory replace, so it needs no network.
func TestListPackages(t *testing.T) {
	root := t.TempDir()
	mkfiles(t, root, map[string]string{
		"main/go.mod":  "module example.com/main\n\ngo 1.21\n\nrequire example.com/dep v1.0.0\n\nreplace example.com/dep => ../dep\n",
		"main/main.go": "package main\n\nimport _ \"example.com/dep/sub\"\n\nfunc main() {}\n",
		"dep/go.mod":   "module example.com/dep\n\ngo 1.21\n",
		"dep/sub/s.go": "package sub\n",
	})
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")

	pkgs, err := listPackages(filepath.Join(root, "main"), "")
	require.NoError(t, err)
	var dep *pkg
	for i := range pkgs {
		if pkgs[i].ImportPath == "example.com/dep/sub" {
			dep = &pkgs[i]
		}
	}
	require.NotNil(t, dep)
	require.NotNil(t, dep.Module)
	require.NotNil(t, dep.Module.Replace)
	assert.Equal(t, filepath.Join(root, "dep"), dep.Module.Replace.Dir)
	assert.Equal(t, filepath.Join(root, "dep", "sub"), dep.Dir)
}

// TestRun covers the command line: a failing gate writes nothing and exits 1.
func TestRun(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	root := t.TempDir()
	mkfiles(t, root, map[string]string{
		"main/go.mod":  "module example.com/main\n\ngo 1.21\n\nrequire example.com/dep v1.0.0\n\nreplace example.com/dep => ../dep\n",
		"main/main.go": "package main\n\nimport _ \"example.com/dep\"\n\nfunc main() {}\n",
		"dep/go.mod":   "module example.com/dep\n\ngo 1.21\n",
		"dep/d.go":     "package dep\n",
	})
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")

	out := filepath.Join(root, "out")
	var stdout, stderr strings.Builder
	code := run([]string{"-dir", filepath.Join(root, "main"), "-out", out}, &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "example.com/dep@local: no license file for package example.com/dep")
	assert.NoDirExists(t, out)

	mkfiles(t, root, map[string]string{"dep/LICENSE": "@mit.txt"})
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-dir", filepath.Join(root, "main"), "-out", out, "-title", "test"}, &stdout, &stderr)
	assert.Equal(t, 0, code, stderr.String())
	assert.FileExists(t, filepath.Join(out, "example.com", "dep@local", "LICENSE"))
	assert.FileExists(t, filepath.Join(out, "index.txt"))
	gover, err := exec.Command("go", "env", "GOVERSION").Output()
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(out, "go@"+strings.TrimSpace(string(gover)), "LICENSE"))
}
