# Lumia 2-PC Bridge

Use games with built-in **Lumia Stream** support in a **2-PC streaming setup**.

Games that support Lumia expect it on the same PC (`localhost:39231`). In a 2-PC setup Lumia runs on the streaming PC, so those games can't reach it. This project fixes that:

```
 GAMING PC                                   STREAMING PC
┌──────────────────────┐                    ┌───────────────────────────┐
│ Game ──► localhost:39231                  │  Lumia Stream             │
│          │           │      your LAN      │   └─ 2-PC Bridge plugin   │
│   LumiaBridge.exe  ──┼──── TCP 39260 ────►│        └─► 127.0.0.1:39231│
└──────────────────────┘                    └───────────────────────────┘
```

* **LumiaBridge.exe** (gaming PC) is a small tray app. It pretends to be Lumia on `localhost:39231` (and `39232` for HTTPS/WSS), plus any extra ports you list, and passes every connection on.
* **2-PC Bridge plugin** (streaming PC) runs inside Lumia Stream, checks the pairing key, and connects each game to Lumia's real API.

Each forwarded port keeps its number: a game talking to `localhost:39250` on the gaming PC reaches `127.0.0.1:39250` on the streaming PC. Everything is forwarded unchanged in both directions: REST calls such as `POST /api/send`, and WebSocket connections, so games that *listen* to Lumia events (chat commands, redeems, etc.) also work.

## Setup

### Streaming PC (where Lumia Stream runs)
1. Make sure Lumia's **Developer API** is turned on (Lumia → Settings → Developer API) and note the API token.
2. Install the **2-PC Bridge** plugin from the Lumia plugin marketplace, or `two_pc_bridge.lumiaplugin` from the [latest release](https://github.com/DanVibesTTV/Lumia-2PC-Bridge/releases/latest), and enable it.
3. Open the plugin's settings and copy the **Pairing Key**.
4. When Windows asks, allow Lumia Stream on **private networks**. If you don't get a prompt, add inbound rules for **TCP 39260** and **UDP 39251** (Private profile only).

### Gaming PC
1. Download [`LumiaBridge.exe`](https://github.com/DanVibesTTV/Lumia-2PC-Bridge/releases/latest/download/LumiaBridge.exe) from the [latest release](https://github.com/DanVibesTTV/Lumia-2PC-Bridge/releases/latest) and run it. Its settings page opens in your browser and a tray icon appears.
2. Click **Find streaming PC**, pick yours (or type its IP), paste the pairing key, and click **Save & connect**. The status dot turns green.
3. In each game, enter the Lumia **API token from the streaming PC**.
4. Optional: enable **Start with Windows** in the tray menu.

Don't run Lumia Stream on the gaming PC at the same time, because it uses the same port. The bridge tells you if the port is taken and starts working as soon as it's free.

## Extra ports (other Lumia plugins)

Some games also talk to a Lumia *plugin* on its own port. Add that port on both sides:

* **Plugin** (streaming PC) → Advanced → *Extra Ports Games May Reach*
* **Bridge app** (gaming PC) → Advanced → *Extra ports to forward*

Both default to **39250**, the [Stream Board Games](https://github.com/DanVibesTTV/Twitch-Board-Games) plugin. The plugin refuses every port that isn't listed. The status card in the bridge app shows each port and whether something answers on the streaming PC.

### Example: Megacity Tycoon (Streamer Mode)

| Where | Setting |
|---|---|
| Streaming PC, 2-PC Bridge plugin | Bridge port **39260** · Extra ports **39250** |
| Streaming PC, Stream Board Games plugin | Port **39250** (default) |
| Gaming PC, bridge app | Bridge port **39260** · Extra ports **39250** (Lumia API 39231 is always forwarded) |
| Gaming PC, Megacity Tycoon | Lumia API port **39231**, plugin port **39250** (defaults), API key **from the streaming PC's Lumia** |

Don't run Lumia Stream on the gaming PC at the same time, because the bridge needs its ports there.

## Upgrading from 1.0

1.0 used **39250** as the bridge port, which clashes with the Stream Board Games plugin. Both the plugin and the app move an existing 39250 setting to **39260** automatically. Update your firewall rule to TCP 39260.

## Tray icon

| Icon | Meaning |
|---|---|
| Purple | Paired, Lumia on the streaming PC is answering |
| Orange | Something needs attention (wrong key, Lumia API off, port in use, extra port not allowed…). Hover or open settings for the reason |
| Grey | Not set up yet |

## Security

* The bridge port should only be reachable on your home network. **Never forward 39260 on your router.**
* The plugin only connects to Lumia's API ports and the extra ports you list, so the bridge can't be used to reach other programs on the streaming PC.
* A connection has to pass **two** checks: the pairing key (checked by the plugin) and the Lumia API token (checked by Lumia itself).
* After 5 wrong pairing keys, an IP is blocked for 60 seconds.
* Use **Allowed Gaming PCs** in the plugin settings to accept only your gaming PC's IP (e.g. `192.168.1.20`) or subnet (`192.168.1.0/24`).
* LAN discovery replies with the PC name and port only, never with the key.
* The gaming-PC settings page only listens on `127.0.0.1` and requires a per-session token, so websites can't change your settings.
* The activity log redacts `token=` values.

Traffic between the PCs is not encrypted (Lumia's own API on `localhost` isn't either). Games that use Lumia's HTTPS port (39232) stay end-to-end encrypted through the bridge.

## Troubleshooting

| Message | Fix |
|---|---|
| *cannot reach the streaming PC* | Wrong IP, plugin disabled, or firewall on the streaming PC blocks TCP 39260 |
| *doesn't allow port …* | Add the port to *Extra Ports Games May Reach* in the plugin settings |
| *plugin … older than 1.1* | Update the 2-PC Bridge plugin in Lumia |
| A port pill says *not answering on streaming PC* | The program behind that port (e.g. the Stream Board Games plugin) isn't running on the streaming PC |
| *pairing key does not match* | Copy the key again from the plugin settings |
| *Lumia's Developer API is not answering* | Turn on Developer API in Lumia; check the API port in the plugin's Advanced settings |
| *port … is used by …* | The bridge names the program holding the port (hover the port label for its full path). Usually it's Lumia Stream running on the gaming PC: close it there |
| *Windows reserves this port* | The port is in an excluded range (Hyper-V, WSL, Docker). Check with `netsh int ipv4 show excludedportrange protocol=tcp` |
| *Find streaming PC* finds nothing | UDP 39251 is blocked or the PCs are on different subnets. Type the IP instead |

Logs are in `%APPDATA%\LumiaBridge\bridge.log` (tray → *Open log folder*). In Lumia, the plugin writes to the dashboard log and sets the variables `status`, `gaming_pc` and `active_connections` (Lumia shows them under the plugin's id).

## Wire protocol

Simple on purpose, so other clients (e.g. a Linux or Steam Deck bridge) are easy to write.

**Tunnel (TCP, default 39260).** The client sends one line:

```
LUMIABRIDGE/1 <pairing-key> <target>\n
```

`<target>` is `http` (Lumia API port, default 39231), `https` (default 39232), `port:<n>` (an extra port, only if the plugin lists it) or `ping`. The key is compared case-insensitively and dashes and spaces are ignored. The plugin answers:

* `OK\n`, then the socket becomes a raw byte pipe to Lumia's API on the streaming PC
* `OK lumia=up|down name=<url-encoded host> version=<v> extra=<port>:up|down,…\n` for `ping`, then the connection closes
* `ERR <code>\n` and the connection closes. Codes: `bad_key`, `not_allowed`, `blocked`, `lumia_unreachable`, `port_not_allowed`, `port_unreachable`, `bad_target`, `bad_protocol`, `timeout`

**Discovery (UDP 39251).** Broadcast `LUMIABRIDGE_DISCOVER/1`. Plugins reply with `{"lumiaBridge":1,"name":"…","port":39260,"version":"…"}`.

## Building

```
# Windows tray app (cross-compiles from any OS)
cd bridge
go mod tidy
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-H=windowsgui -s -w" -o ../dist/LumiaBridge.exe .

# Lumia plugin
npx lumia-plugin validate ./plugin
npx lumia-plugin build ./plugin --out ./dist/two_pc_bridge.lumiaplugin

# End-to-end test (mock Lumia + plugin + bridge, Linux/macOS)
cd bridge && go build -o lumiabridge . && cd ../plugin && npm install && cd ../tools && npm install && NODE_PATH=$PWD/node_modules node e2e-test.js
```

Two-PC simulation (Linux, uses a network namespace as the streaming PC, with the real Stream Board Games plugin):

```
cd tools && npm install && cd two-pc-sim
SBG_PLUGIN_DIR=/path/to/Twitch-Board-Games/lumia-plugin ./run.sh
```

`bridge/rsrc_windows_amd64.syso` holds the exe icon and manifest. Regenerate it with [akavel/rsrc](https://github.com/akavel/rsrc): `rsrc -manifest assets/app.manifest -ico assets/tray_ok.ico -arch amd64 -o rsrc_windows_amd64.syso`.

GitHub Actions (`.github/workflows/build.yml`) builds both files, runs the end-to-end test, and attaches them to a release when you push a `v*` tag.

## License

MIT
