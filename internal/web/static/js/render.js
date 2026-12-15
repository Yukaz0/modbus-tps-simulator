import { renderTps } from "./render-tps.js";
import { esc, findTagByAddr, formatTime, ROLE_LABEL, store, TABLE_SHORT } from "./store.js";

function matchesFilters(tag) {
  const { unit, table, q } = store.filters;
  if (unit !== "all" && String(tag.unit_id) !== unit) return false;
  if (table !== "all" && tag.table !== table) return false;
  if (q) {
    const needle = q.toLowerCase();
    const hay = `${tag.name} ${tag.ref_address} ${tag.address} ${tag.table} ${tag.role} ${tag.data_type}`.toLowerCase();
    if (!hay.includes(needle)) return false;
  }
  return true;
}

function breakerPosition(statusTag) {
  if (!statusTag) return { label: "Tidak ada", cls: "bay-state--err", key: "missing" };
  if (statusTag.data_type === "dbi") {
    const v = Math.round(statusTag.value);
    if (v === 0) return { label: "Transisi 00", cls: "bay-state--warn", key: "inter" };
    if (v === 1) return { label: "Terbuka", cls: "", key: "open" };
    if (v === 2) return { label: "Tertutup", cls: "bay-state--err", key: "close" };
    return { label: "Gangguan 11", cls: "bay-state--warn", key: "bad" };
  }
  const on = statusTag.value !== 0;
  return on
    ? { label: "Tertutup", cls: "bay-state--err", key: "close" }
    : { label: "Terbuka", cls: "", key: "open" };
}

function renderTopbar(s) {
  document.getElementById("endpoint-addr").textContent = `${s.settings.bind_ip}:${s.settings.port}`;
  document.getElementById("client-count").textContent = String((s.clients || []).length);
  document.getElementById("rx-count").textContent = String(s.stats?.rx_frames ?? 0);
  const conn = document.getElementById("conn-state");
  conn.className = "plate-muted";
  if (!s.running) {
    conn.textContent = "Listener berhenti";
  } else if (!store.connected) {
    conn.textContent = "SSE terputus";
  } else {
    conn.textContent = "Aktif";
    conn.className = "plate-live";
  }

  const unitWrap = document.getElementById("unit-filter");
  const units = s.units || [1];
  const unitButtons = [`<button type="button" class="seg-btn${store.filters.unit === "all" ? " is-active" : ""}" data-unit="all">Semua unit</button>`];
  for (const u of units) {
    const active = store.filters.unit === String(u) ? " is-active" : "";
    unitButtons.push(`<button type="button" class="seg-btn${active}" data-unit="${u}">Unit ${u}</button>`);
  }
  unitWrap.innerHTML = unitButtons.join("");

  const memUnit = document.getElementById("mem-unit");
  const curMemUnit = String(store.mem.unit);
  memUnit.innerHTML = units.map((u) => `<option value="${u}"${String(u) === curMemUnit ? " selected" : ""}>Unit ${u}</option>`).join("");
}

function renderBanners(s) {
  const errEl = document.getElementById("status-banner");
  const errText = document.getElementById("status-banner-text");
  if (store.error) {
    errText.textContent = store.error;
    errEl.hidden = false;
  } else if (s.listen_error) {
    errText.textContent = s.listen_error;
    errEl.hidden = false;
  } else {
    errEl.hidden = true;
  }

  const faultEl = document.getElementById("fault-banner");
  const faultText = document.getElementById("fault-banner-text");
  const notes = [];
  if (s.settings.offline) notes.push("Mode offline aktif (slave diam)");
  if (s.settings.response_delay_ms > 0) notes.push(`Delay ${s.settings.response_delay_ms} ms`);
  if (s.settings.drop_every_n > 0) notes.push(`Drop tiap ${s.settings.drop_every_n} paket`);
  if (notes.length > 0) {
    faultText.textContent = `Simulasi gangguan jaringan: ${notes.join(", ")}`;
    faultEl.hidden = false;
  } else {
    faultEl.hidden = true;
  }
}

function renderBays(bays) {
  document.getElementById("bay-count").textContent = `${bays.length} bay`;
  const el = document.getElementById("bays-list");
  if (bays.length === 0) {
    el.innerHTML = `<div class="empty-box"><p>Tidak ada switchgear atau breaker pada filter ini.</p></div>`;
    return;
  }
  el.innerHTML = bays.map((b) => {
    const fb = b.feedback ? findTagByAddr(b.unit_id, b.feedback.table, b.feedback.address, b.feedback.bit_offset) : null;
    const statusTag = fb || b;
    const pos = breakerPosition(statusTag);
    const local = b.is_local;
    const lockAttr = local ? "" : `disabled title="Pindah ke mode Lokal untuk operasi panel"`;
    const isDBI = statusTag.data_type === "dbi";
    const openVal = isDBI ? 1 : 0;
    const closeVal = isDBI ? 2 : 1;
    const modeLabel = b.close_address != null ? `${b.address}/${b.close_address}` : `${b.address}`;
    const lrTag = b.lr ? findTagByAddr(b.unit_id, b.lr.table, b.lr.address, b.lr.bit_offset) : null;
    const lrInfo = b.lr ? `u${b.unit_id}:${b.lr.address}` : "Internal";

    return `
      <article class="bay">
        <div class="bay-head">
          <div class="bay-title">
            <h3>${esc(b.name)}</h3>
          </div>
          <span class="bay-state ${pos.cls}">${pos.label}</span>
        </div>
        <div class="bay-body">
          <div class="bay-controls">
            <button type="button" class="btn btn--sm" data-set-val="${statusTag.id}" data-val="${openVal}" ${lockAttr}>Buka</button>
            <button type="button" class="btn btn--sm" data-set-val="${statusTag.id}" data-val="${closeVal}" ${lockAttr}>Tutup</button>
            ${isDBI ? `
              <button type="button" class="btn btn--sm" data-set-val="${statusTag.id}" data-val="0" ${lockAttr}>Transisi 00</button>
              <button type="button" class="btn btn--sm" data-set-val="${statusTag.id}" data-val="3" ${lockAttr}>Gangguan 11</button>
            ` : ""}
          </div>
          <div class="bay-meta">
            <div class="meta-item"><span class="meta-label">Perintah</span><span>u${b.unit_id}:${modeLabel}</span></div>
            <div class="meta-item"><span class="meta-label">Feedback</span><span>${b.feedback ? `${b.feedback.address} (${b.feedback.travel_ms}ms)` : "Langsung"}</span></div>
            <div class="meta-item"><span class="meta-label">Interlock</span><span>${lrInfo}</span></div>
            <div class="meta-item"><span class="meta-label">Fault</span><span>${b.exception ? `Ex 0${b.exception}` : "Normal"}</span></div>
          </div>
          <div class="bay-foot">
            <div class="seg" role="group" aria-label="Mode Lokal atau Remote ${esc(b.name)}">
              <button type="button" class="seg-btn${local ? " is-active" : ""}" data-set-lr="${b.id}" data-lr-target="${lrTag ? lrTag.id : ""}" data-lr-dt="${lrTag ? lrTag.data_type : ""}" data-lr-inv="${lrTag ? lrTag.invert : "false"}" data-mode="local">Lokal</button>
              <button type="button" class="seg-btn${!local ? " is-active" : ""}" data-set-lr="${b.id}" data-lr-target="${lrTag ? lrTag.id : ""}" data-lr-dt="${lrTag ? lrTag.data_type : ""}" data-lr-inv="${lrTag ? lrTag.invert : "false"}" data-mode="remote">Remote</button>
            </div>
            <div class="bay-controls">
              <button type="button" class="btn btn--sm" data-edit-tag="${b.id}">Ubah</button>
              <button type="button" class="btn btn--sm btn--danger" data-del-tag="${b.id}">Hapus</button>
            </div>
          </div>
        </div>
      </article>
    `;
  }).join("");
}

function renderValueCell(t) {
  if (t.data_type === "bool") {
    const label = t.value ? "ON (1)" : "OFF (0)";
    return `
      <div class="val-cell">
        <button type="button" class="btn btn--sm${t.value ? "" : ""}" data-set-val="${t.id}" data-val="${t.value ? 0 : 1}">${label}</button>
      </div>
    `;
  }
  if (t.data_type === "dbi") {
    const labels = { 0: "00 Inter", 1: "01 Open", 2: "10 Close", 3: "11 Bad" };
    return `
      <div class="val-cell">
        <select class="field" aria-label="Nilai DBI ${esc(t.name)}" data-set-select="${t.id}">
          ${[0, 1, 2, 3].map((v) => `<option value="${v}"${Math.round(t.value) === v ? " selected" : ""}>${labels[v]}</option>`).join("")}
        </select>
      </div>
    `;
  }
  const step = t.data_type.startsWith("float") || (t.scale && t.scale !== 1) ? 0.5 : 1;
  const unitTxt = t.unit ? ` ${esc(t.unit)}` : "";
  if (store.editingId === t.id) {
    return `
      <div class="val-cell">
        <input type="number" step="any" class="inline-input" data-inline-input="${t.id}" value="${t.value}">
      </div>
    `;
  }
  return `
    <div class="val-cell">
      <button type="button" class="btn btn--sm" data-step-val="${t.id}" data-delta="${-step}" aria-label="Kurangi ${esc(t.name)}">-</button>
      <button type="button" class="val-edit" data-start-edit="${t.id}">${t.value}${unitTxt}</button>
      <button type="button" class="btn btn--sm" data-step-val="${t.id}" data-delta="${step}" aria-label="Tambah ${esc(t.name)}">+</button>
    </div>
  `;
}

function renderRegisterTable(tags) {
  document.getElementById("reg-count").textContent = `${tags.length} tag`;
  const tbody = document.getElementById("reg-tbody");
  tbody.innerHTML = tags.map((t) => {
    const bitTxt = t.bit_offset != null ? ` bit ${t.bit_offset}` : "";
    const simTxt = t.sim ? t.sim.mode : "Mati";
    return `
      <tr class="${t.exception ? "is-fault" : ""}">
        <td data-label="Alamat">
          <span class="addr-code">${esc(t.ref_address)}</span>
          <span class="addr-sub">u${t.unit_id} ${TABLE_SHORT[t.table]} ${t.address}${bitTxt}</span>
        </td>
        <td data-label="Nama">
          <strong>${esc(t.name)}</strong>
          <span class="addr-sub">${ROLE_LABEL[t.role] || t.role} / ${t.data_type}</span>
        </td>
        <td data-label="Hex" class="hex-words">${esc((t.words || []).join(" "))}</td>
        <td data-label="Nilai">${renderValueCell(t)}</td>
        <td data-label="Simulasi">
          <button type="button" class="btn btn--sm" data-toggle-sim="${t.id}">${esc(simTxt)}</button>
        </td>
        <td data-label="Fault">
          <select class="field" aria-label="Fault ${esc(t.name)}" data-set-exc="${t.id}">
            <option value="0"${t.exception === 0 ? " selected" : ""}>Normal</option>
            <option value="2"${t.exception === 2 ? " selected" : ""}>Ex 02</option>
            <option value="3"${t.exception === 3 ? " selected" : ""}>Ex 03</option>
            <option value="4"${t.exception === 4 ? " selected" : ""}>Ex 04</option>
            <option value="6"${t.exception === 6 ? " selected" : ""}>Ex 06</option>
          </select>
        </td>
        <td data-label="Aksi">
          <div class="val-cell">
            <button type="button" class="btn btn--sm" data-edit-tag="${t.id}">Ubah</button>
            <button type="button" class="btn btn--sm btn--danger" data-del-tag="${t.id}">Hapus</button>
          </div>
        </td>
      </tr>
    `;
  }).join("");
}

export function renderMemoryMatrix() {
  const m = store.mem.data;
  const grid = document.getElementById("matrix-grid");
  const summary = document.getElementById("matrix-summary");
  if (!m) {
    grid.innerHTML = "";
    return;
  }
  const end = Number(m.start) + Number(m.count) - 1;
  summary.textContent = `Unit ${m.unit_id} ${TABLE_SHORT[m.table]} alamat ${m.start} sampai ${end}`;
  grid.innerHTML = m.cells.map((c) => {
    const owned = c.tag_id ? " is-owned" : "";
    const hit = c.hit_age_ms >= 0 ? " is-hit" : "";
    const tagLabel = c.tag_name ? esc(c.tag_name) : "Kosong";
    return `
      <button type="button" class="mcell${owned}${hit}" data-cell-addr="${c.address}" data-cell-tag="${c.tag_id || ""}">
        <span class="mcell-addr">${esc(c.ref)} (${c.address})</span>
        <span class="mcell-val">${esc(c.hex)}</span>
        <span class="mcell-tag">${tagLabel}</span>
      </button>
    `;
  }).join("");
}

function renderInspector(s) {
  const frames = s.frames || [];
  document.getElementById("frame-tbody").innerHTML = frames.length === 0
    ? `<tr><td colspan="7">Belum ada lalu lintas frame Modbus TCP.</td></tr>`
    : frames.map((f) => {
      const status = f.resp_hex === "" ? "Dropped" : f.exception ? `Ex 0${f.exception}` : `OK ${f.duration_us} us`;
      return `
        <tr class="${f.exception || !f.resp_hex ? "is-fault" : ""}">
          <td>${formatTime(f.time_ms)}</td>
          <td>u${f.unit_id}</td>
          <td>0x${String(f.fc.toString(16)).padStart(2, "0").toUpperCase()} ${esc(f.fc_name)}</td>
          <td>${f.address} (${f.quantity})</td>
          <td class="hex-words">${esc(f.req_hex)}</td>
          <td class="hex-words">${esc(f.resp_hex || "Tidak dibalas")}</td>
          <td>${status}</td>
        </tr>
      `;
    }).join("");

  const logs = s.logs || [];
  document.getElementById("log-count").textContent = `${logs.length} entri`;
  document.getElementById("log-list").innerHTML = logs.length === 0
    ? `<div class="log-row"><span>Belum ada log kejadian.</span></div>`
    : logs.map((l) => `
      <div class="log-row${l.ok ? "" : " is-err"}">
        <span class="log-time">${formatTime(l.time_ms)}</span>
        <span>[${esc(l.source)}] ${esc(l.text)}</span>
      </div>
    `).join("");
}

export function render(onSnap = null) {
  const s = store.state;
  const loadingEl = document.getElementById("state-loading");
  const emptyEl = document.getElementById("state-empty");
  const viewOps = document.getElementById("view-operasi");
  const viewMem = document.getElementById("view-memori");
  const viewFrame = document.getElementById("view-frame");
  const viewTps = document.getElementById("view-tps");

  for (const btn of document.querySelectorAll("[data-tab]")) {
    const active = btn.dataset.tab === store.filters.tab;
    btn.setAttribute("aria-selected", active ? "true" : "false");
  }
  document.getElementById("table-filter").value = store.filters.table;
  const searchEl = document.getElementById("search-filter");
  if (document.activeElement !== searchEl) {
    searchEl.value = store.filters.q;
  }

  if (!s) {
    loadingEl.hidden = false;
    emptyEl.hidden = true;
    viewOps.hidden = true;
    viewMem.hidden = true;
    viewFrame.hidden = true;
    viewTps.hidden = true;
    return;
  }

  loadingEl.hidden = true;
  renderTopbar(s);
  renderBanners(s);

  const tab = store.filters.tab;
  const filtered = s.tags.filter(matchesFilters);
  if (tab === "operasi" && filtered.length === 0) {
    emptyEl.hidden = false;
    viewOps.hidden = true;
    viewMem.hidden = true;
    viewFrame.hidden = true;
    viewTps.hidden = true;
    return;
  }

  emptyEl.hidden = true;
  viewOps.hidden = tab !== "operasi";
  viewMem.hidden = tab !== "memori";
  viewFrame.hidden = tab !== "frame";
  viewTps.hidden = tab !== "tps";

  // jangan bangun ulang DOM saat dropdown sedang dibuka (SSE tiap tick menutupnya)
  const ae = document.activeElement;
  if (tab === "operasi" && ae && ae.tagName === "SELECT" && viewOps.contains(ae)) return;

  if (tab === "operasi") {
    const bays = filtered.filter((t) => t.role === "breaker");
    const nonBays = filtered.filter((t) => t.role !== "breaker");
    renderBays(bays);
    renderRegisterTable(nonBays);
  } else if (tab === "memori") {
    renderMemoryMatrix();
  } else if (tab === "frame") {
    renderInspector(s);
  } else if (tab === "tps") {
    renderTps(viewTps, onSnap);
  }
}
