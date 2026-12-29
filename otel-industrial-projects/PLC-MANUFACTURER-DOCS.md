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
| Siemens | S7-1500 CPU | OPC UA server | [S7-1500 OPC UA configuration](https://docs.tia.siemens.cloud/r/simatic_s7_1500_et_200mp_manual_collection_enus_20/comprehensive-information/communication-function-manuals/communication/opc-ua-communication/using-the-s7-1500-as-an-opc-ua-server/configuring-the-opc-ua-server/enabling-the-opc-ua-server?contentId=h~rlKCFJghZTj2LiKrhPZA) | Check firmware, server activation and user rights. |
| Rockwell / Allen-Bradley | ControlLogix 5570 / 5560 | EtherNet/IP (CIP) | [1756-UM001 ControlLogix controllers](https://literature.rockwellautomation.com/idc/groups/literature/documents/um/1756-um001_-en-p.pdf) | Check the controller and communication module configuration. |
| Mitsubishi Electric | MELSEC iQ-F FX5 | SLMP | [FX5 SLMP user manual](https://dl.mitsubishielectric.com/dl/fa/document/manual/plcf/jy997d56001/jy997d56001k.pdf) | Check the CPU and Ethernet module support and frame type. |
| Honeywell | ControlEdge PLC | OPC UA | [ControlEdge PLC product documentation](https://process.honeywell.com/us/en/products/process-automation/modular-controllers/controledge-plc) | Confirm the installed version and configured access. |
| Schneider Electric | Modicon / Modbus with EcoStruxure OPC UA Server Expert | OPC UA gateway | [MFR53158 user guide](https://www.se.com/hk/en/download/document/MFR53158/) | Separate server software; verify licensing and device mapping. |
| CODESYS | CODESYS Modbus | Modbus TCP and serial RTU | [CODESYS Modbus help](https://content.helpme-codesys.com/en/CODESYS%20Modbus/_mod_start_page.html) | Public help. Availability depends on the target runtime and its installed components. |

The links describe vendor interfaces, not an OpenTelemetry deployment recipe.
Keep device credentials and certificates in the site's approved secret store.
Verify network access, read permissions and polling rates with the plant owner
before connecting a collector to production equipment.

To extend the index, add a manufacturer-owned document, the exact product
family and interface, and any documented access or licensing requirements.
Mark unknown requirements as unknown. Do not copy vendor manuals into this
repository or infer support from a protocol name alone.
