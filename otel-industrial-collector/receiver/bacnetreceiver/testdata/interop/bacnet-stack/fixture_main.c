/*
 * Fixture BACnet/IP device for interop testing (device instance 1234 by
 * default). Built by replacing apps/server/main.c of bacnet-stack 1.4.2 so it
 * links against the stock object files. Creates exactly six objects.
 * Prints one JSON line to stdout once the datalink socket is bound and the
 * fixture is in place. Diagnostics go to stderr.
 */
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "bacnet/bacdef.h"
#include "bacnet/apdu.h"
#include "bacnet/bacenum.h"
#include "bacnet/dcc.h"
#include "bacnet/iam.h"
#include "bacnet/npdu.h"
#include "bacnet/basic/binding/address.h"
#include "bacnet/basic/object/device.h"
#include "bacnet/basic/object/ai.h"
#include "bacnet/basic/object/av.h"
#include "bacnet/basic/object/bi.h"
#include "bacnet/basic/object/bv.h"
#include "bacnet/basic/object/ms-input.h"
#include "bacnet/basic/object/msv.h"
#include "bacnet/basic/services.h"
#include "bacnet/basic/sys/mstimer.h"
#include "bacnet/basic/tsm/tsm.h"
#include "bacnet/datalink/datalink.h"
#include "bacnet/datalink/dlenv.h"

static uint8_t Rx_Buf[MAX_MPDU] = { 0 };

static void fail(const char *what)
{
    fprintf(stderr, "fixture setup failed: %s\n", what);
    exit(1);
}

static void Create_Fixture(void)
{
    /* analog-input 1: -7.5 degrees-celsius, out-of-service TRUE
       (Status_Flags bit out-of-service follows Out_Of_Service) */
    if (Analog_Input_Create(1) != 1) {
        fail("AI1 create");
    }
    Analog_Input_Present_Value_Set(1, -7.5f);
    if (!Analog_Input_Units_Set(1, UNITS_DEGREES_CELSIUS)) {
        fail("AI1 units");
    }
    Analog_Input_Out_Of_Service_Set(1, true);

    /* analog-value 1: 42.25 percent, no flags */
    if (Analog_Value_Create(1) != 1) {
        fail("AV1 create");
    }
    if (!Analog_Value_Present_Value_Set(1, 42.25f, 16)) {
        fail("AV1 pv");
    }
    if (!Analog_Value_Units_Set(1, UNITS_PERCENT)) {
        fail("AV1 units");
    }

    /* binary-input 1: active */
    if (Binary_Input_Create(1) != 1) {
        fail("BI1 create");
    }
    if (!Binary_Input_Present_Value_Set(1, BINARY_ACTIVE)) {
        fail("BI1 pv");
    }

    /* binary-value 1: inactive */
    if (Binary_Value_Create(1) != 1) {
        fail("BV1 create");
    }
    if (!Binary_Value_Present_Value_Set(1, BINARY_INACTIVE)) {
        fail("BV1 pv");
    }

    /* multi-state-input 1: 2 */
    if (Multistate_Input_Create(1) != 1) {
        fail("MSI1 create");
    }
    if (!Multistate_Input_Present_Value_Set(1, 2)) {
        fail("MSI1 pv");
    }

    /* multi-state-value 1: 3 */
    if (Multistate_Value_Create(1) != 1) {
        fail("MSV1 create");
    }
    if (!Multistate_Value_Present_Value_Set(1, 3)) {
        fail("MSV1 pv");
    }
}

static void Init_Service_Handlers(void)
{
    Device_Init(NULL);
    apdu_set_unconfirmed_handler(
        SERVICE_UNCONFIRMED_WHO_IS, handler_who_is_who_am_i_unicast);
    apdu_set_unrecognized_service_handler_handler(handler_unrecognized_service);
    apdu_set_confirmed_handler(
        SERVICE_CONFIRMED_READ_PROPERTY, handler_read_property);
    apdu_set_confirmed_handler(
        SERVICE_CONFIRMED_READ_PROP_MULTIPLE, handler_read_property_multiple);
    apdu_set_confirmed_handler(
        SERVICE_CONFIRMED_DEVICE_COMMUNICATION_CONTROL,
        handler_device_communication_control);
}

int main(int argc, char *argv[])
{
    BACNET_ADDRESS src = { 0 };
    uint16_t pdu_len = 0;
    struct mstimer task_timer, tsm_timer;
    uint32_t device_id = 1234;

    if (argc > 1) {
        device_id = (uint32_t)strtoul(argv[1], NULL, 0);
    }
    Device_Set_Object_Instance_Number(device_id);
    address_init();
    Init_Service_Handlers();
    Create_Fixture();
    dlenv_init(); /* binds the UDP socket (BACNET_IP_PORT, default 47808) */
    atexit(datalink_cleanup);
    Send_I_Am(&Handler_Transmit_Buffer[0]);
    mstimer_set(&task_timer, 1000UL);
    mstimer_set(&tsm_timer, 50UL);

    printf("{\"event\":\"ready\",\"peer\":\"bacnet-stack\"}\n");
    fflush(stdout);

    for (;;) {
        pdu_len = datalink_receive(&src, &Rx_Buf[0], MAX_MPDU, 1);
        if (pdu_len) {
            npdu_handler(&src, &Rx_Buf[0], pdu_len);
        }
        if (mstimer_expired(&task_timer)) {
            mstimer_reset(&task_timer);
            dcc_timer_seconds(1);
            datalink_maintenance_timer(1);
            dlenv_maintenance_timer(1);
        }
        if (mstimer_expired(&tsm_timer)) {
            mstimer_reset(&tsm_timer);
            tsm_timer_milliseconds(50);
        }
    }
    return 0;
}
