const http = require("http");
const { WebSocketServer, WebSocket } = require("ws");
const { spawn } = require("child_process");
const fs = require("fs"); const os = require("os"); const path = require("path"); const dgram = require("dgram"); const net = require("net");
const PluginClass = require("../plugin/main.js");
const assert = (c, m) => { if (!c) { console.error("FAIL:", m); process.exit(1); } console.log("PASS:", m); };
const sleep = (ms) => new Promise(r => setTimeout(r, ms));

(async () => {
  // mock Lumia on 49231
  const received = [];
  const srv = http.createServer((req, res) => {
    let body = ""; req.on("data", d => body += d); req.on("end", () => {
      received.push({ method: req.method, url: req.url, body });
      res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify({ status: 200, message: "ok" }));
    });
  });
  const wss = new WebSocketServer({ server: srv, path: "/api" });
  const wsMsgs = [];
  wss.on("connection", (ws, req) => { ws.send(JSON.stringify({ type: "states", data: { on: 1 }, url: req.url })); ws.on("message", m => wsMsgs.push(m.toString())); });
  await new Promise(r => srv.listen(49231, "127.0.0.1", r));

  // plugin with fake lumia
  let settings = { lumiaApiPort: 49231, lumiaApiHttpsPort: 49232 };
  const vars = {}; const toasts = [];
  const lumia = {
    getSettings: () => settings, setSettings: s => settings = s, updateSettings: u => settings = { ...settings, ...u },
    setVariable: async (k, v) => { vars[k] = v; }, updateConnection: async () => {}, showToast: async t => toasts.push(t),
    log: async () => {}, dashboardLog: async (m) => console.log("  [lumia log]", m),
  };
  const plugin = new PluginClass({}, { lumia });
  await plugin.onload();
  assert(/^[A-Z0-9]{4}-[A-Z0-9]{4}-[A-Z0-9]{4}$/.test(settings.pairingKey), "plugin generated pairing key " + settings.pairingKey);
  assert(vars.status === "listening", "plugin listening");

  // discovery
  const disc = await new Promise((resolve) => {
    const s = dgram.createSocket("udp4"); s.on("message", m => { s.close(); resolve(JSON.parse(m)); });
    s.bind(0, () => s.send("LUMIABRIDGE_DISCOVER/1", 39251, "127.0.0.1")); setTimeout(() => resolve(null), 1500);
  });
  assert(disc && disc.port === 39260 && disc.lumiaBridge === 1 && !JSON.stringify(disc).includes(settings.pairingKey), "discovery reply without key: " + JSON.stringify(disc));

  // bridge
  const home = fs.mkdtempSync(path.join(os.tmpdir(), "lb-"));
  fs.writeFileSync(path.join(home, "config.json"), JSON.stringify({ host: "127.0.0.1", port: 39260, key: settings.pairingKey.toLowerCase(), localHttpPort: 39231, localHttpsPort: 39232, forwardHttps: true, extraPorts: [] }));
  const bridge = spawn(process.env.BRIDGE_BIN || "../bridge/lumiabridge", ["--headless", "--minimized"], { env: { ...process.env, LUMIA_BRIDGE_HOME: home } });
  let out = ""; bridge.stdout.on("data", d => out += d);
  await sleep(1500);
  const uiUrl = (out.match(/Settings page: (\S+)/) || [])[1];
  assert(uiUrl, "bridge started, UI at " + uiUrl);

  // REST alert through bridge (game uses localhost)
  const r = await fetch("http://localhost:39231/api/send?token=SECRET123", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ type: "alert", params: { value: "twitch-follower" } }) });
  const j = await r.json();
  assert(r.status === 200 && j.message === "ok", "REST /api/send forwarded, response returned");
  assert(received.at(-1).url === "/api/send?token=SECRET123" && received.at(-1).body.includes("twitch-follower"), "mock Lumia got exact request incl. token");

  // keep-alive multiple requests
  for (let i = 0; i < 3; i++) await (await fetch("http://127.0.0.1:39231/api/send?token=x", { method: "POST", body: "{}" })).text();
  assert(received.length === 4, "4 requests received");

  // websocket both directions
  const ws = new WebSocket("ws://127.0.0.1:39231/api?token=SECRET123");
  const first = await new Promise((res, rej) => { ws.on("message", m => res(JSON.parse(m))); ws.on("error", rej); });
  assert(first.type === "states", "WebSocket event Lumia→game");
  ws.send(JSON.stringify({ type: "alert", params: { value: "kick-follower" } })); await sleep(300);
  assert(wsMsgs.some(m => m.includes("kick-follower")), "WebSocket message game→Lumia");
  assert(vars.active_connections >= 1, "plugin counts active connections: " + vars.active_connections);
  assert(toasts.length === 1, "one connect toast");
  ws.close(); await sleep(300);

  // status via UI
  const u = new URL(uiUrl); const token = u.searchParams.get("t");
  await sleep(500);
  const st = await (await fetch(`http://${u.host}/api/status`, { headers: { "X-Bridge-Token": token } })).json();
  assert(st.state === "ok" && st.alertsSent === 4, "bridge status ok, alerts counted: " + JSON.stringify({ state: st.state, msg: st.message, alerts: st.alertsSent }));
  const forb = await fetch(`http://${u.host}/api/status`);
  assert(forb.status === 403, "UI API rejects requests without token");
  const logs = await (await fetch(`http://${u.host}/api/log`, { headers: { "X-Bridge-Token": token } })).json();
  assert(logs.some(l => l.includes("token=***")) && !logs.some(l => l.includes("SECRET123")), "log redacts token");

  // wrong key via UI test endpoint -> descriptive
  const t = await (await fetch(`http://${u.host}/api/test`, { method: "POST", headers: { "X-Bridge-Token": token }, body: JSON.stringify({ host: "127.0.0.1", port: 39260, key: "WRONG" }) })).json();
  assert(!t.ok && t.message.includes("pairing key"), "wrong key explained: " + t.message);

  // Lumia down -> warn status
  srv.close(); wss.close(); for (const c of wss.clients) c.terminate(); await sleep(200);
  const t2 = await (await fetch(`http://${u.host}/api/test`, { method: "POST", headers: { "X-Bridge-Token": token }, body: JSON.stringify({ host: "127.0.0.1", port: 39260, key: settings.pairingKey }) })).json();
  assert(!t2.ok && t2.message.includes("Developer API"), "Lumia down explained: " + t2.message);
  const r502 = await fetch("http://127.0.0.1:39231/api/send", { method: "POST", body: "{}" });
  assert(r502.status === 502, "game gets 502 with reason when Lumia down: " + (await r502.text()).trim());

  // brute force block
  for (let i = 0; i < 5; i++) await fetch(`http://${u.host}/api/test`, { method: "POST", headers: { "X-Bridge-Token": token }, body: JSON.stringify({ host: "127.0.0.1", port: 39260, key: "BAD" + i }) });
  const t3 = await (await fetch(`http://${u.host}/api/test`, { method: "POST", headers: { "X-Bridge-Token": token }, body: JSON.stringify({ host: "127.0.0.1", port: 39260, key: settings.pairingKey }) })).json();
  assert(!t3.ok && t3.message.includes("blocked"), "brute force block: " + t3.message);

  // allowlist reject
  plugin._failures.clear();
  settings.allowedClients = "10.0.0.0/8";
  const t4 = await (await fetch(`http://${u.host}/api/test`, { method: "POST", headers: { "X-Bridge-Token": token }, body: JSON.stringify({ host: "127.0.0.1", port: 39260, key: settings.pairingKey }) })).json();
  console.log("  (loopback is always allowed) ->", t4.message);

  bridge.kill(); await plugin.onunload();
  assert(vars.status === "stopped", "plugin unloads cleanly");
  console.log("\nALL TESTS PASSED"); process.exit(0);
})().catch(e => { console.error(e); process.exit(1); });
