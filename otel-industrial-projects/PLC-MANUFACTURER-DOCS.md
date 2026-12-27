# PLC manufacturer documentation

This index links to public vendor documentation for industrial interfaces.
Use it to check the interface supported by a specific controller, runtime and
firmware before choosing a collector or gateway. An entry does not imply that
an OpenTelemetry receiver supports every device in the product family.

| Vendor | Product family | Documented interface | Vendor documentation | Access and integration notes |
| --- | --- | --- | --- | --- |
| Beckhoff | TwinCAT 3, TF6250 | Modbus TCP | [TF6250 TwinCAT 3 Modbus TCP](https://infosys.beckhoff.com/content/1033/tf6250_tc3_modbus_tcp/index.html) | Public manual. Check the installed function and device configuration before polling. |
| Beckhoff | TwinCAT 3, TE1000 | ADS | [TwinCAT 3 ADS Basics](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/index.html) | Public manual. ADS is a separate interface; plan a suitable adapter or gateway. |
| Phoenix Contact | PLCnext Technology | OPC UA | [OPC UA overview](https://www.plcnext.help/te/Communication_interfaces/OPC_UA/OPC_UA.htm) | Public help. Check the controller's server configuration, certificate trust and exposed variables. |
| CODESYS | CODESYS Modbus | Modbus TCP and serial RTU | [CODESYS Modbus help](https://content.helpme-codesys.com/en/CODESYS%20Modbus/_mod_start_page.html) | Public help. Availability depends on the target runtime and its installed components. |

The links describe vendor interfaces, not an OpenTelemetry deployment recipe.
Keep device credentials and certificates in the site's approved secret store.
Verify network access, read permissions and polling rates with the plant owner
before connecting a collector to production equipment.

To extend the index, add a manufacturer-owned document, the exact product
family and interface, and any documented access or licensing requirements.
Mark unknown requirements as unknown. Do not copy vendor manuals into this
repository or infer support from a protocol name alone.
