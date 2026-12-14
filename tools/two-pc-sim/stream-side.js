// Simulated streaming PC (own network namespace): mock Lumia API, real Stream Board Games plugin, 2-PC Bridge plugin.
const http = require("http"); const net = require("net"); const fs = require("fs");
const { WebSocketServer } = require("ws");
const DIR = "/tmp/lb"; const ev = (o) => fs.appendFileSync(DIR + "/events.jsonl", JSON.stringify(o) + "\n");
const mkLumia = (name, settings) => ({
  getSettings: () => settings.v, setSettings: s => settings.v = s, updateSettings: u => settings.v = { ...settings.v, ...u },
  setVariable: async () => {}, updateConnection: async () => {}, showToast: async () => {}, log: async () => {},
  dashboardLog: async (m) => ev({ src: name, log: String(m) }),
  triggerAlert: async (a) => ev({ src: name, alert: a.alert, vars: a.extraSettings }),
});
(async () => {
  const srv = http.createServer((req, res) => { let b = ""; req.on("data", d => b += d); req.on("end", () => { ev({ src: "lumia-rest", url: req.url, body: b }); res.end('{"status":200}'); }); });
  new WebSocketServer({ server: srv, path: "/api" }).on("connection", (ws) => { ws.send('{"type":"states"}'); ws.on("message", m => ev({ src: "lumia-ws", msg: m.toString() })); });
  await new Promise(r => srv.listen(39231, "127.0.0.1", r));

  const SBG = require(process.env.SBG_PLUGIN_DIR + "/main.js");
  const sbgSettings = { v: {} };
  const sbg = new SBG(require(process.env.SBG_PLUGIN_DIR + "/manifest.json"), { lumia: mkLumia("sbg", sbgSettings), plugin: require(process.env.SBG_PLUGIN_DIR + "/manifest.json") });
  if (typeof sbg.updateConnection !== "function") { sbg.updateConnection = (s) => sbg.lumia.updateConnection(s); ev({ src: "note", msg: "SBG plugin calls this.updateConnection, which the SDK base class lacks; shimmed" }); }
  await sbg.onload();

  const Bridge = require(__dirname + "/../../plugin/main.js");
  const bs = { v: { listenPort: 39250 } }; // a 1.0 install that still has the old default
  const bridge = new Bridge(require(__dirname + "/../../plugin/manifest.json"), { lumia: mkLumia("bridge", bs), plugin: require(__dirname + "/../../plugin/manifest.json") });
  await bridge.onload();
  fs.writeFileSync(DIR + "/key", bs.v.pairingKey);
  ev({ src: "setup", bridgePort: bs.v.listenPort, sbgListening: !!sbg.server });

  fs.rmSync(DIR + "/ns.sock", { force: true });
  net.createServer((c) => { const u = net.connect(bs.v.listenPort, "127.0.0.1"); c.pipe(u); u.pipe(c); u.on("error", () => c.destroy()); c.on("error", () => u.destroy()); })
    .listen(DIR + "/ns.sock", () => ev({ src: "setup", ready: true }));
  process.on("SIGTERM", () => process.exit(0));
})();
