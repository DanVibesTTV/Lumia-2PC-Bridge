const net = require("net"); const fs = require("fs"); const path = require("path"); const os = require("os"); const { spawn } = require("child_process");
const { WebSocket } = require("ws");
const DIR = "/tmp/lb"; const sleep = ms => new Promise(r => setTimeout(r, ms));
const events = () => fs.existsSync(DIR + "/events.jsonl") ? fs.readFileSync(DIR + "/events.jsonl", "utf8").trim().split("\n").filter(Boolean).map(JSON.parse) : [];
let exeRef = null, outRef = () => "";
const die = (m) => { console.error(m); console.error("--- exe log ---\n" + outRef()); exeRef?.kill(); process.exit(1); };
const assert = (c, m) => { if (!c) die("FAIL: " + m); console.log("PASS: " + m); };
(async () => {
  for (let i = 0; i < 50 && !events().some(e => e.ready); i++) await sleep(100);
  const setup = events().find(e => e.bridgePort);
  assert(setup.bridgePort === 39260, "plugin migrated 1.0 port 39250 → 39260");
  assert(setup.sbgListening, "Stream Board Games plugin listens on 39250 next to the bridge plugin (no clash)");
  // "LAN": 127.0.0.2:39260 on the gaming PC side reaches the streaming PC namespace
  net.createServer(c => { const u = net.connect(DIR + "/ns.sock"); c.pipe(u); u.pipe(c); u.on("error", () => c.destroy()); c.on("error", () => u.destroy()); }).listen(39260, "127.0.0.2");

  const home = fs.mkdtempSync(path.join(os.tmpdir(), "lb-home-"));
  const key = fs.readFileSync(DIR + "/key", "utf8");
  fs.writeFileSync(path.join(home, "config.json"), JSON.stringify({ host: "127.0.0.2", port: 39250, key, localHttpPort: 39231, localHttpsPort: 39232, forwardHttps: false }));
  const exe = spawn(process.env.BRIDGE_BIN || __dirname + "/../../bridge/lumiabridge", ["--headless", "--minimized"], { env: { ...process.env, LUMIA_BRIDGE_HOME: home } });
  let out = ""; exe.stdout.on("data", d => out += d); exeRef = exe; outRef = () => out;
  await sleep(2500);
  const cfg = JSON.parse(fs.readFileSync(path.join(home, "config.json")));
  assert(cfg.port === 39260 && JSON.stringify(cfg.extraPorts) === "[39250]" && cfg.configVersion === 2, "exe migrated 1.0 config: port 39260, extraPorts [39250]");
  const ui = new URL(out.match(/Settings page: (\S+)/)[1]); const T = ui.searchParams.get("t");
  const api = async (p, m = "GET", b) => (await fetch(`http://${ui.host}${p}`, { method: m, headers: { "X-Bridge-Token": T }, body: b && JSON.stringify(b) })).json();

  // What Megacity Tycoon's Streamer Mode does (desktop/streamer/lumia.js), unchanged ports:
  const h = await fetch("http://127.0.0.1:39250/health", { signal: AbortSignal.timeout(2000) }); const hb = await h.json();
  assert(h.ok && hb.ok && hb.plugin, "GET :39250/health reaches the Stream Board Games plugin on the streaming PC: " + hb.plugin + " " + hb.version);
  const a = await fetch("http://127.0.0.1:39250/alert", { method: "POST", headers: { "Content-Type": "application/json", "X-BoardGames": "1" },
    body: JSON.stringify({ key: "game_ended", vars: { gameName: "Megacity Tycoon", winnerName: "DanVibes" }, title: "Game Ended", text: "DanVibes won!" }) });
  assert(a.ok && (await a.json()).as === "game_ended", "POST :39250/alert accepted");
  await sleep(200);
  const fired = events().find(e => e.src === "sbg" && e.alert === "game_ended");
  assert(fired && fired.vars.winnerName === "DanVibes", "Lumia alert game_ended fired on streaming PC with winnerName=DanVibes");

  const ws = new WebSocket("ws://127.0.0.1:39231/api?token=APIKEY&name=MegacityTycoon");
  await new Promise((res, rej) => { ws.on("message", res); ws.on("error", rej); });
  ws.send(JSON.stringify({ type: "chatbot-message", params: { value: "Who wins?" } })); await sleep(300);
  assert(events().some(e => e.src === "lumia-ws" && e.msg.includes("Who wins?")), "Lumia API WebSocket :39231 (prediction/chat) reaches streaming PC");
  ws.close();

  await sleep(10500);
  let st = await api("/api/status");
  console.log("  status:", st.state, "|", st.message); for (const p of st.ports) console.log(`  port :${p.port} ${p.label} listening=${p.listening} remote=${p.remote}`);
  assert(st.state === "ok" && st.ports.find(p => p.port === 39250).remote === "up", "status ok, :39250 reported answering");
  assert(st.alertsSent >= 1, "alert counted: " + st.alertsSent);

  // port not allowed by plugin
  await api("/api/config", "POST", { ...cfg, extraPorts: [39250, 40000] }); await sleep(2500);
  st = await api("/api/status");
  assert(st.state === "warn" && st.message.includes("40000"), "warns when plugin doesn't allow a port: " + st.message);
  const r = await fetch("http://127.0.0.1:40000/x", { method: "POST", body: "{}" });
  const t = await r.text();
  assert(r.status === 502 && t.includes("Extra Ports Games May Reach"), "game on :40000 gets 502 with reason");
  // plugin can't be used to reach its own bridge port or unlisted local ports
  const raw = await new Promise(res => { const s = net.connect(39260, "127.0.0.2", () => s.write(`LUMIABRIDGE/1 ${key} port:22\n`)); let d = ""; s.on("data", x => d += x); s.on("close", () => res(d)); });
  assert(raw.trim() === "ERR port_not_allowed", "unlisted port (22) refused by plugin");

  exe.kill(); console.log("\nALL 1.1 TESTS PASSED"); process.exit(0);
})().catch(e => die(e?.stack || e));
