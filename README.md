# Lumia 2-PC Bridge

Use games with built-in **Lumia Stream** support in a **2-PC streaming setup**.

Games that support Lumia expect it on the same PC (`localhost:39231`). In a 2-PC setup Lumia runs on the streaming PC, so those games can't reach it. This project fixes that:

```
 GAMING PC                                   STREAMING PC
┌──────────────────────┐                    ┌───────────────────────────┐
│ Game ──► localhost:39231                  │  Lumia Stream             │
│          │           │      your LAN      │   └─ 2-PC Bridge plugin   │
│   LumiaBridge.exe  ──┼──── TCP 39250 ────►│        └─► 127.0.0.1:39231│
└──────────────────────┘                    └───────────────────────────┘
```

* **LumiaBridge.exe** (gaming PC) is a small tray app. It pretends to be Lumia on `localhost:39231` (and `39232` for HTTPS/WSS) and passes every connection on.
* **2-PC Bridge plugin** (streaming PC) runs inside Lumia Stream, checks the pairing key, and connects each game to Lumia's real API.

Everything is forwarded unchanged in both directions: REST calls such as `POST /api/send`, and WebSocket connections, so games that *listen* to Lumia events (chat commands, redeems, etc.) also work.

## Setup

### Streaming PC (where Lumia Stream runs)
1. Make sure Lumia's **Developer API** is turned on (Lumia → Settings → Developer API) and note the API token.
2. Install `two_pc_bridge.lumiaplugin` in Lumia and enable it.
3. Open the plugin's settings and copy the **Pairing Key**.
4. When Windows asks, allow Lumia Stream on **private networks**. If you don't get a prompt, add inbound rules for **TCP 39250** and **UDP 39251** (Private profile only).

### Gaming PC
1. Run `LumiaBridge.exe`. Its settings page opens in your browser and a tray icon appears.
2. Click **Find streaming PC**, pick yours (or type its IP), paste the pairing key, and click **Save & connect**. The status dot turns green.
3. In each game, enter the Lumia **API token from the streaming PC**.
4. Optional: enable **Start with Windows** in the tray menu.

Don't run Lumia Stream on the gaming PC at the same time, because it uses the same port. The bridge tells you if the port is taken and starts working as soon as it's free.

## Tray icon

| Icon | Meaning |
|---|---|
| Purple | Paired, Lumia on the streaming PC is answering |
| Orange | Something needs attention (wrong key, Lumia API off, port in use…). Hover or open settings for the reason |
| Grey | Not set up yet |

## Security

* The bridge port should only be reachable on your home network. **Never forward 39250 on your router.**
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
| *cannot reach the streaming PC* | Wrong IP, plugin disabled, or firewall on the streaming PC blocks TCP 39250 |
| *pairing key does not match* | Copy the key again from the plugin settings |
| *Lumia's Developer API is not answering* | Turn on Developer API in Lumia; check the API port in the plugin's Advanced settings |
| *port 39231 is in use* | Lumia Stream (or another app) is running on the gaming PC. Close it |
| *Find streaming PC* finds nothing | UDP 39251 is blocked or the PCs are on different subnets. Type the IP instead |

Logs are in `%APPDATA%\LumiaBridge\bridge.log` (tray → *Open log folder*). In Lumia, the plugin writes to the dashboard log and sets the variables `status`, `gaming_pc` and `active_connections` (Lumia shows them under the plugin's id).

## Wire protocol

Simple on purpose, so other clients (e.g. a Linux or Steam Deck bridge) are easy to write.

**Tunnel (TCP, default 39250).** The client sends one line:

```
LUMIABRIDGE/1 <pairing-key> <target>\n
```

`<target>` is `http` (Lumia API port, default 39231), `https` (default 39232) or `ping`. The key is compared case-insensitively and dashes and spaces are ignored. The plugin answers:

* `OK\n`, then the socket becomes a raw byte pipe to Lumia's API on the streaming PC
* `OK lumia=up|down name=<url-encoded host> version=<v>\n` for `ping`, then the connection closes
* `ERR <code>\n` and the connection closes. Codes: `bad_key`, `not_allowed`, `blocked`, `lumia_unreachable`, `bad_target`, `bad_protocol`, `timeout`

**Discovery (UDP 39251).** Broadcast `LUMIABRIDGE_DISCOVER/1`. Plugins reply with `{"lumiaBridge":1,"name":"…","port":39250,"version":"…"}`.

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

`bridge/rsrc_windows_amd64.syso` holds the exe icon and manifest. Regenerate it with [akavel/rsrc](https://github.com/akavel/rsrc): `rsrc -manifest assets/app.manifest -ico assets/tray_ok.ico -arch amd64 -o rsrc_windows_amd64.syso`.

GitHub Actions (`.github/workflows/build.yml`) builds both files, runs the end-to-end test, and attaches them to a release when you push a `v*` tag.

## License

MIT
