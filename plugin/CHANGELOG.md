# Changelog

## 1.1.1
- The plugin description and setup guide now link to the latest LumiaBridge.exe download for the gaming PC.

## 1.1.0
- Forward extra local ports, e.g. 39250 for the Stream Board Games plugin, so games on the gaming PC can reach other Lumia plugins too. Only ports in "Extra Ports Games May Reach" are allowed.
- The default bridge port is now 39260, because 39250 belongs to the Stream Board Games plugin. Existing installs on 39250 move to 39260 automatically.
- The bridge app's status check now also reports whether each extra port answers.

## 1.0.0
- First release: TCP bridge with pairing key, optional IP allow-list, LAN discovery, HTTP and HTTPS API forwarding.
