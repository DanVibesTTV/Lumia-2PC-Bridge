const { Plugin } = require("@lumiastream/plugin");
const net = require("net");
const dgram = require("dgram");
const os = require("os");
const crypto = require("crypto");

const PROTOCOL = "LUMIABRIDGE/1";
const DISCOVER_REQUEST = "LUMIABRIDGE_DISCOVER/1";
const DISCOVERY_PORT = 39251;
const VERSION = "1.1.0";
const LEGACY_PORT = 39250;
const HANDSHAKE_TIMEOUT_MS = 5000;
const MAX_HANDSHAKE_BYTES = 512;
const MAX_FAILURES = 5;
const FAILURE_WINDOW_MS = 60_000;
const BLOCK_MS = 60_000;
const KEY_ALPHABET = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ";

const DEFAULTS = {
	listenPort: 39260,
	lumiaApiPort: 39231,
	lumiaApiHttpsPort: 39232,
	discoveryEnabled: true,
	notifyOnConnect: true,
	extraPorts: "39250",
};

function generateKey() {
	const bytes = crypto.randomBytes(12);
	let out = "";
	for (let i = 0; i < 12; i++) {
		out += KEY_ALPHABET[bytes[i] % KEY_ALPHABET.length];
		if (i === 3 || i === 7) out += "-";
	}
	return out;
}

function normalizeKey(key) {
	return String(key ?? "").toUpperCase().replace(/[^A-Z0-9]/g, "");
}

function keysMatch(a, b) {
	const ha = crypto.createHash("sha256").update(normalizeKey(a)).digest();
	const hb = crypto.createHash("sha256").update(normalizeKey(b)).digest();
	return crypto.timingSafeEqual(ha, hb);
}

function cleanAddress(address) {
	if (!address) return "";
	return address.startsWith("::ffff:") ? address.slice(7) : address;
}

function ipv4ToInt(ip) {
	const parts = ip.split(".").map(Number);
	if (parts.length !== 4 || parts.some((p) => !Number.isInteger(p) || p < 0 || p > 255)) return null;
	return ((parts[0] << 24) | (parts[1] << 16) | (parts[2] << 8) | parts[3]) >>> 0;
}

function parseAllowList(text) {
	return String(text ?? "")
		.split(/[,\s;]+/)
		.map((entry) => entry.trim())
		.filter(Boolean)
		.map((entry) => {
			const [ip, bitsText] = entry.split("/");
			const base = ipv4ToInt(ip);
			if (base === null) return { exact: ip.toLowerCase() };
			const bits = bitsText === undefined ? 32 : Number(bitsText);
			if (!Number.isInteger(bits) || bits < 0 || bits > 32) return null;
			const mask = bits === 0 ? 0 : (0xffffffff << (32 - bits)) >>> 0;
			return { base: (base & mask) >>> 0, mask };
		})
		.filter(Boolean);
}

function isAllowed(rules, address) {
	if (!rules.length) return true;
	if (address === "127.0.0.1" || address === "::1") return true;
	const value = ipv4ToInt(address);
	return rules.some((rule) => {
		if (rule.exact) return rule.exact === address.toLowerCase();
		return value !== null && ((value & rule.mask) >>> 0) === rule.base;
	});
}

function parsePorts(text) {
	return [...new Set(
		String(text ?? "")
			.split(/[,\s;]+/)
			.map((p) => Number(p))
			.filter((p) => Number.isInteger(p) && p > 0 && p < 65536)
	)];
}

function probePort(port, timeoutMs = 1500) {
	return new Promise((resolve) => {
		const socket = net.connect({ host: "127.0.0.1", port });
		const done = (ok) => {
			socket.destroy();
			resolve(ok);
		};
		socket.setTimeout(timeoutMs, () => done(false));
		socket.once("connect", () => done(true));
		socket.once("error", () => done(false));
	});
}

class TwoPcBridgePlugin extends Plugin {
	constructor(manifest, context) {
		super(manifest, context);
		this._server = null;
		this._udp = null;
		this._sockets = new Set();
		this._failures = new Map();
		this._knownClients = new Set();
		this._applyingKey = false;
	}

	async onload() {
		await this._migrate();
		await this._ensureKey();
		await this._start();
	}

	async onupdate() {
		await this._migrate();
	}

	// 1.0 defaulted to 39250, which the Stream Board Games plugin already uses on the same PC.
	async _migrate() {
		if (Number(this.settings?.listenPort) === LEGACY_PORT) {
			this._applyingKey = true;
			try {
				this.updateSettings({ listenPort: DEFAULTS.listenPort });
			} finally {
				this._applyingKey = false;
			}
			await this.lumia.dashboardLog(`2-PC Bridge: bridge port moved from ${LEGACY_PORT} to ${DEFAULTS.listenPort}. Use ${DEFAULTS.listenPort} in the bridge app on the gaming PC.`, "warn");
		}
	}

	_extraPorts() {
		const raw = this.settings?.extraPorts;
		return parsePorts(raw === undefined || raw === null ? DEFAULTS.extraPorts : raw);
	}

	async onunload() {
		await this._stop();
		await this._setStatus("stopped");
		await this.lumia.updateConnection(false);
	}

	async onsettingsupdate(settings, previous = {}) {
		if (this._applyingKey) return;
		if (!normalizeKey(settings?.pairingKey)) {
			await this._ensureKey();
		}
		const restartKeys = ["listenPort", "discoveryEnabled"];
		const needsRestart = restartKeys.some((k) => settings?.[k] !== previous?.[k]);
		if (needsRestart || !this._server) {
			await this._stop();
			await this._start();
		}
	}

	_cfg(key) {
		const value = this.settings?.[key];
		return value === undefined || value === null || value === "" ? DEFAULTS[key] : value;
	}

	async _ensureKey() {
		if (normalizeKey(this.settings?.pairingKey)) return;
		const key = generateKey();
		this._applyingKey = true;
		try {
			this.updateSettings({ pairingKey: key });
		} finally {
			this._applyingKey = false;
		}
		await this.lumia.dashboardLog(`2-PC Bridge: new pairing key generated (${key}).`, "info");
	}

	async _start() {
		const port = Number(this._cfg("listenPort"));
		try {
			await new Promise((resolve, reject) => {
				const server = net.createServer((socket) => this._onClient(socket));
				server.once("error", reject);
				server.listen({ port, host: "0.0.0.0" }, () => {
					server.removeListener("error", reject);
					server.on("error", (err) => this._onServerError(err));
					this._server = server;
					resolve();
				});
			});
		} catch (err) {
			const reason = err?.code === "EADDRINUSE" ? `port ${port} is already in use` : err?.message ?? String(err);
			await this._setStatus("error");
			await this.lumia.updateConnection(false);
			await this.lumia.showToast({ message: `2-PC Bridge could not start: ${reason}.`, type: "error" });
			await this.lumia.dashboardLog(`2-PC Bridge could not start: ${reason}.`, "error");
			return;
		}

		if (this._cfg("discoveryEnabled")) this._startDiscovery(port);

		await this._setStatus("listening");
		await this.lumia.updateConnection(true);
		await this.lumia.log(`2-PC Bridge listening on TCP ${port}.`, "info");
	}

	async _stop() {
		for (const socket of this._sockets) socket.destroy();
		this._sockets.clear();
		if (this._udp) {
			try {
				this._udp.close();
			} catch {}
			this._udp = null;
		}
		if (this._server) {
			const server = this._server;
			this._server = null;
			await new Promise((resolve) => server.close(() => resolve()));
		}
		await this._updateConnectionCount();
	}

	async _onServerError(err) {
		await this.lumia.dashboardLog(`2-PC Bridge server error: ${err?.message ?? err}`, "error");
	}

	_startDiscovery(port) {
		const udp = dgram.createSocket({ type: "udp4", reuseAddr: true });
		udp.on("error", (err) => {
			this.lumia.log(`2-PC Bridge discovery disabled: ${err?.message ?? err}`, "warn");
			try {
				udp.close();
			} catch {}
			if (this._udp === udp) this._udp = null;
		});
		udp.on("message", (msg, rinfo) => {
			if (msg.toString("utf8").trim() !== DISCOVER_REQUEST) return;
			const rules = parseAllowList(this.settings?.allowedClients);
			if (!isAllowed(rules, cleanAddress(rinfo.address))) return;
			const reply = JSON.stringify({
				lumiaBridge: 1,
				name: os.hostname(),
				port,
				version: VERSION,
			});
			udp.send(reply, rinfo.port, rinfo.address);
		});
		udp.bind(DISCOVERY_PORT, "0.0.0.0");
		this._udp = udp;
	}

	_isBlocked(address) {
		const entry = this._failures.get(address);
		return Boolean(entry?.blockedUntil && entry.blockedUntil > Date.now());
	}

	_recordFailure(address) {
		const now = Date.now();
		const entry = this._failures.get(address) ?? { count: 0, first: now, blockedUntil: 0 };
		if (now - entry.first > FAILURE_WINDOW_MS) {
			entry.count = 0;
			entry.first = now;
		}
		entry.count += 1;
		if (entry.count >= MAX_FAILURES) {
			entry.blockedUntil = now + BLOCK_MS;
			this.lumia.dashboardLog(`2-PC Bridge: blocked ${address} for 60 s after repeated wrong pairing keys.`, "warn");
		}
		this._failures.set(address, entry);
	}

	_onClient(socket) {
		const address = cleanAddress(socket.remoteAddress);
		const reject = (code) => {
			socket.end(`ERR ${code}\n`);
			setTimeout(() => socket.destroy(), 500);
		};

		if (!isAllowed(parseAllowList(this.settings?.allowedClients), address)) return reject("not_allowed");
		if (this._isBlocked(address)) return reject("blocked");

		socket.setNoDelay(true);
		let buffer = Buffer.alloc(0);
		const timer = setTimeout(() => reject("timeout"), HANDSHAKE_TIMEOUT_MS);

		const onData = (chunk) => {
			buffer = Buffer.concat([buffer, chunk]);
			const newline = buffer.indexOf(0x0a);
			if (newline === -1) {
				if (buffer.length > MAX_HANDSHAKE_BYTES) {
					clearTimeout(timer);
					socket.removeListener("data", onData);
					reject("bad_request");
				}
				return;
			}
			clearTimeout(timer);
			socket.removeListener("data", onData);
			socket.pause();
			const line = buffer.subarray(0, newline).toString("utf8").replace(/\r$/, "");
			const rest = buffer.subarray(newline + 1);
			this._handleHandshake(socket, address, line, rest, reject).catch((err) => {
				this.lumia.log(`2-PC Bridge handshake error: ${err?.message ?? err}`, "error");
				reject("internal");
			});
		};
		socket.on("data", onData);
		socket.on("error", () => {});
	}

	async _handleHandshake(socket, address, line, rest, reject) {
		const [protocol, key, target] = line.split(" ");
		if (protocol !== PROTOCOL) return reject("bad_protocol");
		if (!keysMatch(key, this.settings?.pairingKey)) {
			this._recordFailure(address);
			return reject("bad_key");
		}
		this._failures.delete(address);

		if (target === "ping") {
			const extras = this._extraPorts();
			const [up, ...extraUp] = await Promise.all([
				probePort(Number(this._cfg("lumiaApiPort"))),
				...extras.map((p) => probePort(p)),
			]);
			const extraText = extras.map((p, i) => `${p}:${extraUp[i] ? "up" : "down"}`).join(",");
			socket.end(`OK lumia=${up ? "up" : "down"} name=${encodeURIComponent(os.hostname())} version=${VERSION} extra=${extraText}\n`);
			return;
		}

		const upstreamPort = this._resolveTarget(target);
		if (upstreamPort === null) return reject("bad_target");
		if (upstreamPort === 0) return reject("port_not_allowed");

		const upstream = net.connect({ host: "127.0.0.1", port: upstreamPort });
		upstream.setNoDelay(true);
		upstream.once("error", () => {
			if (!socket.writableEnded) reject(target === "http" || target === "https" ? "lumia_unreachable" : "port_unreachable");
		});
		upstream.once("connect", () => {
			upstream.removeAllListeners("error");
			socket.write("OK\n");
			if (rest.length) upstream.write(rest);
			socket.pipe(upstream);
			upstream.pipe(socket);
			socket.resume();
			this._track(socket, upstream, address);
		});
	}

	_resolveTarget(target) {
		if (target === "http") return Number(this._cfg("lumiaApiPort"));
		if (target === "https") return Number(this._cfg("lumiaApiHttpsPort"));
		const match = /^port:(\d{1,5})$/.exec(target ?? "");
		if (!match) return null;
		const port = Number(match[1]);
		if (port === Number(this._cfg("listenPort"))) return 0;
		return this._extraPorts().includes(port) ? port : 0;
	}

	_track(socket, upstream, address) {
		this._sockets.add(socket);
		this._sockets.add(upstream);
		const cleanup = () => {
			socket.destroy();
			upstream.destroy();
			const removed = this._sockets.delete(socket);
			this._sockets.delete(upstream);
			if (removed) this._updateConnectionCount();
		};
		socket.on("close", cleanup);
		upstream.on("close", cleanup);
		socket.on("error", cleanup);
		upstream.on("error", cleanup);

		this._updateConnectionCount();
		this.lumia.setVariable("gaming_pc", address);
		if (!this._knownClients.has(address)) {
			this._knownClients.add(address);
			this.lumia.dashboardLog(`2-PC Bridge: gaming PC ${address} connected.`, "success");
			if (this._cfg("notifyOnConnect")) {
				this.lumia.showToast({ message: `2-PC Bridge: gaming PC ${address} connected.`, type: "success" });
			}
		}
	}

	async _updateConnectionCount() {
		await this.lumia.setVariable("active_connections", Math.floor(this._sockets.size / 2));
	}

	async _setStatus(status) {
		await this.lumia.setVariable("status", status);
	}
}

module.exports = TwoPcBridgePlugin;
