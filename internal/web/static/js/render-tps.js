import { api } from "./api.js";
import { esc, store } from "./store.js";

const PRESETS = [
  {
    label: "1.000 nilai/dtk",
    bulk_tags: 200,
    addr_base: 1000,
    bulk_table: "input_register",
    bulk_data_type: "float32",
    extra_rtus: 0,
    port_base: 15020,
    tags_per_rtu: 50,
    change_rate_hz: 5,
    chaos_drop_pct: 0,
    loopback_pollers: 0,
  },
  {
    label: "10.000 nilai/dtk",
    bulk_tags: 1000,
    addr_base: 1000,
    bulk_table: "input_register",
    bulk_data_type: "float32",
    extra_rtus: 0,
    port_base: 15020,
    tags_per_rtu: 50,
    change_rate_hz: 10,
    chaos_drop_pct: 0,
    loopback_pollers: 0,
  },
  {
    label: "25.000 nilai/dtk",
    bulk_tags: 2500,
    addr_base: 1000,
    bulk_table: "input_register",
    bulk_data_type: "float32",
    extra_rtus: 0,
    port_base: 15020,
    tags_per_rtu: 50,
    change_rate_hz: 10,
    chaos_drop_pct: 0,
    loopback_pollers: 0,
  },
  {
    label: "Multi-RTU 20x50",
    bulk_tags: 0,
    addr_base: 1000,
    bulk_table: "input_register",
    bulk_data_type: "float32",
    extra_rtus: 20,
    port_base: 15020,
    tags_per_rtu: 50,
    change_rate_hz: 2,
    chaos_drop_pct: 0,
    loopback_pollers: 0,
  },
  {
    label: "Uji mandiri loopback",
    bulk_tags: 500,
    addr_base: 1000,
    bulk_table: "input_register",
    bulk_data_type: "float32",
    extra_rtus: 2,
    port_base: 15020,
    tags_per_rtu: 50,
    change_rate_hz: 10,
    chaos_drop_pct: 0,
    loopback_pollers: 4,
  },
];

function renderStatsHtml(t) {
  const m = t.metrics || {};
  const cfg = t.config || {};
  const target = ((cfg.bulk_tags || 0) + (cfg.extra_rtus || 0) * (cfg.tags_per_rtu || 0)) * (cfg.change_rate_hz || 0);
  const endpoints = m.active_endpoints || (1 + (t.active_rtu_ports?.length || 0));
  return `
    <div class="stat-cell stat-cell--plate">
      <span class="stat-label">Nilai terkirim / dtk</span>
      <span class="stat-value">${Math.round(m.delivered_per_s || 0)}</span>
    </div>
    <div class="stat-cell">
      <span class="stat-label">Nilai dibangkitkan / dtk</span>
      <span class="stat-value">${Math.round(m.generated_per_s || 0)}</span>
    </div>
    <div class="stat-cell">
      <span class="stat-label">Target skenario / dtk</span>
      <span class="stat-value">${Math.round(target)}</span>
    </div>
    <div class="stat-cell">
      <span class="stat-label">Frame poll / dtk</span>
      <span class="stat-value">${(m.requests_per_s || 0).toFixed(1)}</span>
    </div>
    <div class="stat-cell">
      <span class="stat-label">Koneksi / endpoint</span>
      <span class="stat-value">${m.connections_open || 0} / ${endpoints}</span>
    </div>
    <div class="stat-cell">
      <span class="stat-label">CPU dan memori</span>
      <span class="stat-value">${(m.cpu_pct || 0).toFixed(1)}% / ${(m.rss_mb || 0).toFixed(1)} MB</span>
    </div>
  `;
}

function renderTraceHtml(history) {
  const list = history || [];
  if (list.length < 2) {
    return `
      <div class="trace-head">
        <span>Menunggu sampel TPS 1 Hz...</span>
        <button type="button" class="btn btn--sm" id="tps-pause-trace">${store.tracePaused ? "Lanjutkan grafik" : "Jeda grafik"}</button>
      </div>
      <svg class="trace-svg" viewBox="0 0 1200 200" preserveAspectRatio="none" role="img" aria-label="Grafik throughput nilai dibangkitkan dan terkirim"></svg>
    `;
  }
  const w = 1200;
  const h = 200;
  const pad = 12;
  const maxVal = Math.max(10, ...list.map((d) => Math.max(d.generated_per_s || 0, d.delivered_per_s || 0)));
  const toPts = (key) => list.map((d, i) => {
    const x = pad + (i / (list.length - 1)) * (w - pad * 2);
    const y = h - pad - ((d[key] || 0) / maxVal) * (h - pad * 2);
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  }).join(" ");

  return `
    <div class="trace-head">
      <div class="trace-legend">
        <span><span class="trace-swatch trace-swatch--deliv"></span>Terkirim</span>
        <span><span class="trace-swatch trace-swatch--gen"></span>Dibangkitkan</span>
        <span>Puncak ${Math.round(maxVal)} nilai/dtk</span>
      </div>
      <button type="button" class="btn btn--sm" id="tps-pause-trace">${store.tracePaused ? "Lanjutkan grafik" : "Jeda grafik"}</button>
    </div>
    <svg class="trace-svg" viewBox="0 0 ${w} ${h}" preserveAspectRatio="none" role="img" aria-label="Grafik throughput nilai dibangkitkan dan terkirim">
      <polyline class="trace-line-gen" points="${toPts("generated_per_s")}" />
      <polyline class="trace-line-deliv" points="${toPts("delivered_per_s")}" />
    </svg>
  `;
}

function portsSummary(t) {
  const ports = t.active_rtu_ports || [];
  if (ports.length === 0) return "";
  return `Port virtual RTU aktif: ${ports[0]} sampai ${ports[ports.length - 1]} (${ports.length} endpoint)`;
}

function applyFormValues(cfg) {
  const set = (id, v) => {
    const el = document.getElementById(id);
    if (el) el.value = String(v);
  };
  set("tps-bulk", cfg.bulk_tags ?? 200);
  set("tps-addr", cfg.addr_base ?? 1000);
  set("tps-table", cfg.bulk_table || "input_register");
  set("tps-dt", cfg.bulk_data_type || "float32");
  set("tps-rtus", cfg.extra_rtus ?? 0);
  set("tps-port", cfg.port_base ?? 15020);
  set("tps-tags-rtu", cfg.tags_per_rtu ?? 50);
  set("tps-hz", cfg.change_rate_hz ?? 10);
  set("tps-chaos", cfg.chaos_drop_pct ?? 0);
  set("tps-loopback", cfg.loopback_pollers ?? 0);
}

function bindLiveButtons(root, onSnap) {
  const pauseBtn = document.getElementById("tps-pause-trace");
  if (pauseBtn) {
    pauseBtn.onclick = () => {
      store.tracePaused = !store.tracePaused;
      renderTps(root, onSnap);
    };
  }
}

export function renderTps(root, onSnap) {
  const s = store.state;
  if (!s || !s.tps) return;
  const t = s.tps;
  const cfg = t.config || {};
  if (!store.tracePaused) {
    store.frozenHistory = t.history;
  }
  const hist = store.tracePaused ? (store.frozenHistory || t.history) : t.history;

  const existingForm = document.getElementById("tps-form");
  if (existingForm) {
    document.getElementById("tps-stats").innerHTML = renderStatsHtml(t);
    document.getElementById("tps-trace").innerHTML = renderTraceHtml(hist);
    document.getElementById("tps-submit").textContent = t.running ? "Terapkan dan mulai ulang" : "Mulai TPS";
    document.getElementById("tps-stop").disabled = !t.running;
    document.getElementById("tps-burst").disabled = !t.running;
    document.getElementById("tps-ports").textContent = portsSummary(t);
    bindLiveButtons(root, onSnap);
    return;
  }

  root.innerHTML = `
    <div class="tps-layout">
      <div class="panel-head">
        <h2>Generator beban TPS Modbus</h2>
        <span class="panel-count">${t.running ? "Berjalan" : "Siaga"}</span>
      </div>

      <div class="tps-stats" id="tps-stats">${renderStatsHtml(t)}</div>

      <div class="trace-panel" id="tps-trace">${renderTraceHtml(hist)}</div>

      <div class="tps-panel">
        <div class="tps-presets">
          <span>Preset cepat:</span>
          ${PRESETS.map((p, i) => `<button type="button" class="btn btn--sm" data-tps-preset="${i}">${esc(p.label)}</button>`).join("")}
        </div>

        <form id="tps-form" novalidate>
          <div class="tps-form-grid">
            <div class="form-row">
              <label for="tps-bulk">Bulk tag server utama</label>
              <input id="tps-bulk" name="bulk_tags" class="field" type="number" min="0" max="20000" value="${cfg.bulk_tags ?? 200}">
            </div>
            <div class="form-row">
              <label for="tps-addr">Alamat awal bulk</label>
              <input id="tps-addr" name="addr_base" class="field" type="number" min="0" max="65535" value="${cfg.addr_base ?? 1000}">
            </div>
            <div class="form-row">
              <label for="tps-table">Tabel bulk</label>
              <select id="tps-table" name="bulk_table" class="field">
                <option value="input_register"${cfg.bulk_table === "input_register" ? " selected" : ""}>3x Input Register</option>
                <option value="holding_register"${cfg.bulk_table === "holding_register" ? " selected" : ""}>4x Holding Register</option>
              </select>
            </div>
            <div class="form-row">
              <label for="tps-dt">Tipe data bulk</label>
              <select id="tps-dt" name="bulk_data_type" class="field">
                <option value="float32"${cfg.bulk_data_type !== "uint16" ? " selected" : ""}>float32 (2 word)</option>
                <option value="uint16"${cfg.bulk_data_type === "uint16" ? " selected" : ""}>uint16 (1 word)</option>
              </select>
            </div>
            <div class="form-row">
              <label for="tps-hz">Frekuensi mutasi (Hz)</label>
              <input id="tps-hz" name="change_rate_hz" class="field" type="number" min="0" max="200" step="0.5" value="${cfg.change_rate_hz ?? 10}">
            </div>
            <div class="form-row">
              <label for="tps-rtus">Virtual RTU tambahan</label>
              <input id="tps-rtus" name="extra_rtus" class="field" type="number" min="0" max="500" value="${cfg.extra_rtus ?? 0}">
            </div>
            <div class="form-row">
              <label for="tps-port">Port awal virtual RTU</label>
              <input id="tps-port" name="port_base" class="field" type="number" min="1024" max="65535" value="${cfg.port_base ?? 15020}">
            </div>
            <div class="form-row">
              <label for="tps-tags-rtu">Tag per virtual RTU</label>
              <input id="tps-tags-rtu" name="tags_per_rtu" class="field" type="number" min="1" max="500" value="${cfg.tags_per_rtu ?? 50}">
            </div>
            <div class="form-row">
              <label for="tps-chaos">Chaos putus koneksi (%)</label>
              <input id="tps-chaos" name="chaos_drop_pct" class="field" type="number" min="0" max="100" step="1" value="${cfg.chaos_drop_pct ?? 0}">
            </div>
            <div class="form-row">
              <label for="tps-loopback">Poller loopback internal</label>
              <input id="tps-loopback" name="loopback_pollers" class="field" type="number" min="0" max="32" value="${cfg.loopback_pollers ?? 0}">
            </div>
          </div>

          <p class="form-help" id="tps-form-error" aria-live="polite"></p>

          <div class="tps-actions">
            <button type="submit" class="btn btn--primary" id="tps-submit">${t.running ? "Terapkan dan mulai ulang" : "Mulai TPS"}</button>
            <button type="button" class="btn btn--danger" id="tps-stop" ${!t.running ? "disabled" : ""}>Hentikan TPS</button>
            <button type="button" class="btn" id="tps-burst" ${!t.running ? "disabled" : ""}>Kirim burst 5.000 nilai</button>
            <span class="panel-count" id="tps-ports">${esc(portsSummary(t))}</span>
          </div>
        </form>
      </div>
    </div>
  `;

  bindLiveButtons(root, onSnap);

  for (const btn of root.querySelectorAll("[data-tps-preset]")) {
    btn.onclick = async () => {
      const preset = PRESETS[Number(btn.dataset.tpsPreset)];
      const errEl = document.getElementById("tps-form-error");
      errEl.textContent = "";
      try {
        applyFormValues(preset);
        onSnap(await api.startTps(preset));
      } catch (e) {
        errEl.textContent = e.message;
      }
    };
  }

  document.getElementById("tps-form").onsubmit = async (ev) => {
    ev.preventDefault();
    const errEl = document.getElementById("tps-form-error");
    errEl.textContent = "";
    const fd = new FormData(ev.currentTarget);
    const payload = {
      bulk_tags: Number(fd.get("bulk_tags")),
      addr_base: Number(fd.get("addr_base")),
      bulk_table: String(fd.get("bulk_table")),
      bulk_data_type: String(fd.get("bulk_data_type")),
      extra_rtus: Number(fd.get("extra_rtus")),
      port_base: Number(fd.get("port_base")),
      tags_per_rtu: Number(fd.get("tags_per_rtu")),
      change_rate_hz: Number(fd.get("change_rate_hz")),
      chaos_drop_pct: Number(fd.get("chaos_drop_pct")) || 0,
      loopback_pollers: Number(fd.get("loopback_pollers")) || 0,
    };
    try {
      onSnap(await api.startTps(payload));
    } catch (e) {
      errEl.textContent = e.message;
    }
  };

  document.getElementById("tps-stop").onclick = async () => {
    onSnap(await api.stopTps());
  };

  document.getElementById("tps-burst").onclick = async () => {
    const errEl = document.getElementById("tps-form-error");
    errEl.textContent = "";
    try {
      onSnap(await api.burstTps(5000));
    } catch (e) {
      errEl.textContent = e.message;
    }
  };
}
