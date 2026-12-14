import { api } from "./api.js";
import { formatRef, store } from "./store.js";

let editingTagId = null;

function setVal(id, v) {
  const el = document.getElementById(id);
  if (el) el.value = v ?? "";
}

function updateRefPreview() {
  const table = document.getElementById("f-table").value;
  const addr = Number(document.getElementById("f-address").value) || 0;
  document.getElementById("f-ref-preview").textContent = `Referensi ${formatRef(table, addr)}`;
}

function syncRoleVisibility() {
  const role = document.getElementById("f-role").value;
  const table = document.getElementById("f-table").value;
  const isControl = role === "breaker" || role === "setpoint";
  document.getElementById("fs-control").hidden = !isControl;
  document.getElementById("row-close-addr").hidden = role !== "breaker";
  document.getElementById("row-auto-fb").hidden = editingTagId !== null || !isControl;
  const isBit = table === "coil" || table === "discrete_input";
  document.getElementById("f-bit-offset").disabled = isBit;
  if (isBit) document.getElementById("f-bit-offset").value = "";
}

export function openTagDialog(tag = null, preset = null) {
  const dlg = document.getElementById("tag-dialog");
  const errEl = document.getElementById("tag-form-error");
  errEl.textContent = "";
  editingTagId = tag ? tag.id : null;
  document.getElementById("tag-dlg-title").textContent = tag ? `Ubah tag: ${tag.name}` : "Tambah tag Modbus";
  document.getElementById("btn-delete-tag").hidden = !tag;

  const src = tag || {
    unit_id: preset?.unit_id ?? Number(store.filters.unit === "all" ? 1 : store.filters.unit),
    role: preset?.role ?? "telemetry",
    table: preset?.table ?? "holding_register",
    address: preset?.address ?? 0,
    data_type: preset?.data_type ?? "uint16",
    word_order: "",
    name: "",
    unit: "",
    value: 0,
    scale: 1,
    offset: 0,
    exception: 0,
    invert: false,
    local: false,
    pulse_ms: 500,
  };

  setVal("f-unit-id", src.unit_id);
  setVal("f-role", src.role);
  setVal("f-table", src.table);
  setVal("f-address", src.address);
  setVal("f-datatype", src.data_type);
  setVal("f-word-order", src.word_order || "");
  setVal("f-name", src.name);
  setVal("f-unit", src.unit || "");
  setVal("f-value", src.value ?? 0);
  setVal("f-bit-offset", src.bit_offset ?? "");
  setVal("f-scale", src.scale || 1);
  setVal("f-offset", src.offset || 0);
  setVal("f-exception", src.exception || 0);
  document.getElementById("f-invert").checked = Boolean(src.invert);

  setVal("f-sim-mode", src.sim?.mode || "");
  setVal("f-sim-period", src.sim?.period_s ?? 30);
  setVal("f-sim-min", src.sim?.min ?? 0);
  setVal("f-sim-max", src.sim?.max ?? 100);

  setVal("f-fb-table", src.feedback?.table || "");
  setVal("f-fb-addr", src.feedback?.address ?? 0);
  setVal("f-fb-bit", src.feedback?.bit_offset ?? "");
  setVal("f-fb-travel", src.feedback?.travel_ms ?? 2000);
  setVal("f-close-addr", src.close_address ?? "");
  setVal("f-pulse-ms", src.pulse_ms ?? 500);
  setVal("f-lr-table", src.lr?.table || "");
  setVal("f-lr-addr", src.lr?.address ?? 10);
  document.getElementById("f-local").checked = Boolean(src.local);
  document.getElementById("f-auto-fb").checked = true;

  updateRefPreview();
  syncRoleVisibility();
  dlg.showModal();
}

export function openSettingsDialog() {
  const s = store.state?.settings;
  if (!s) return;
  document.getElementById("settings-form-error").textContent = "";
  setVal("s-bind-ip", s.bind_ip);
  setVal("s-port", s.port);
  document.getElementById("s-port").disabled = Boolean(store.state.locked_port);
  setVal("s-unit-id", s.default_unit_id);
  setVal("s-word-order", s.word_order);
  setVal("s-unmapped", s.unmapped_policy);
  setVal("s-local-exc", s.local_reject_exception);
  setVal("s-delay", s.response_delay_ms);
  setVal("s-drop", s.drop_every_n);
  document.getElementById("s-offline").checked = Boolean(s.offline);
  document.getElementById("settings-dialog").showModal();
}

function buildTagPayload() {
  const num = (id) => Number(document.getElementById(id).value);
  const optNum = (id) => {
    const v = document.getElementById(id).value.trim();
    return v === "" ? null : Number(v);
  };
  const role = document.getElementById("f-role").value;
  const simMode = document.getElementById("f-sim-mode").value;
  const fbTable = document.getElementById("f-fb-table").value;
  const lrTable = document.getElementById("f-lr-table").value;

  return {
    unit_id: num("f-unit-id"),
    role,
    table: document.getElementById("f-table").value,
    address: num("f-address"),
    bit_offset: optNum("f-bit-offset"),
    data_type: document.getElementById("f-datatype").value,
    word_order: document.getElementById("f-word-order").value,
    name: document.getElementById("f-name").value.trim(),
    unit: document.getElementById("f-unit").value.trim(),
    value: num("f-value"),
    scale: num("f-scale") || 1,
    offset: num("f-offset") || 0,
    exception: num("f-exception") || 0,
    invert: document.getElementById("f-invert").checked,
    sim: simMode ? {
      mode: simMode,
      min: num("f-sim-min"),
      max: num("f-sim-max"),
      period_s: num("f-sim-period"),
    } : null,
    feedback: fbTable ? {
      table: fbTable,
      address: num("f-fb-addr"),
      bit_offset: optNum("f-fb-bit"),
      travel_ms: num("f-fb-travel"),
    } : null,
    close_address: role === "breaker" ? optNum("f-close-addr") : null,
    pulse_ms: num("f-pulse-ms") || 0,
    lr: lrTable ? {
      table: lrTable,
      address: num("f-lr-addr"),
    } : null,
    local: document.getElementById("f-local").checked,
    auto_create_feedback: document.getElementById("f-auto-fb").checked,
  };
}

export function showUndoDelete(tag, onRefresh) {
  store.deletedTag = tag;
  const bar = document.getElementById("undo-bar");
  document.getElementById("undo-text").textContent = `Tag "${tag.name}" dihapus.`;
  bar.hidden = false;
  if (store.undoTimer) clearTimeout(store.undoTimer);
  store.undoTimer = setTimeout(() => {
    bar.hidden = true;
    store.deletedTag = null;
  }, 8000);
}

export function bindDialogs(applySnapshot) {
  document.getElementById("f-table").addEventListener("change", () => {
    updateRefPreview();
    syncRoleVisibility();
  });
  document.getElementById("f-address").addEventListener("input", updateRefPreview);
  document.getElementById("f-role").addEventListener("change", syncRoleVisibility);

  for (const btn of document.querySelectorAll("[data-close-dialog]")) {
    btn.addEventListener("click", () => {
      document.getElementById(btn.dataset.closeDialog).close();
    });
  }

  document.getElementById("tag-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const errEl = document.getElementById("tag-form-error");
    const nameInput = document.getElementById("f-name");
    if (!nameInput.value.trim()) {
      nameInput.setAttribute("aria-invalid", "true");
      errEl.textContent = "Nama tag wajib diisi.";
      nameInput.focus();
      return;
    }
    nameInput.removeAttribute("aria-invalid");
    try {
      const payload = buildTagPayload();
      const snap = editingTagId
        ? await api.updateTag(editingTagId, payload)
        : await api.createTag(payload);
      applySnapshot(snap);
      document.getElementById("tag-dialog").close();
    } catch (e) {
      errEl.textContent = e.message;
    }
  });

  document.getElementById("btn-delete-tag").addEventListener("click", async () => {
    if (!editingTagId) return;
    const tag = store.state.tags.find((t) => t.id === editingTagId);
    try {
      const snap = await api.deleteTag(editingTagId);
      applySnapshot(snap);
      document.getElementById("tag-dialog").close();
      if (tag) showUndoDelete(tag);
    } catch (e) {
      document.getElementById("tag-form-error").textContent = e.message;
    }
  });

  document.getElementById("btn-undo-delete").addEventListener("click", async () => {
    const tag = store.deletedTag;
    if (!tag) return;
    document.getElementById("undo-bar").hidden = true;
    store.deletedTag = null;
    try {
      const snap = await api.createTag({ ...tag, auto_create_feedback: false });
      applySnapshot(snap);
    } catch (e) {
      store.error = e.message;
    }
  });

  document.getElementById("settings-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const errEl = document.getElementById("settings-form-error");
    try {
      const payload = {
        bind_ip: document.getElementById("s-bind-ip").value.trim(),
        port: Number(document.getElementById("s-port").value),
        default_unit_id: Number(document.getElementById("s-unit-id").value),
        word_order: document.getElementById("s-word-order").value,
        unmapped_policy: document.getElementById("s-unmapped").value,
        local_reject_exception: Number(document.getElementById("s-local-exc").value),
        response_delay_ms: Number(document.getElementById("s-delay").value) || 0,
        drop_every_n: Number(document.getElementById("s-drop").value) || 0,
        offline: document.getElementById("s-offline").checked,
      };
      const snap = await api.saveSettings(payload);
      applySnapshot(snap);
      document.getElementById("settings-dialog").close();
    } catch (e) {
      errEl.textContent = e.message;
    }
  });
}
