import { api, subscribeEvents } from "./api.js";
import { bindDialogs, openSettingsDialog, openTagDialog, showUndoDelete } from "./dialogs.js";
import { render, renderMemoryMatrix } from "./render.js";
import { store, writeUrlFilters } from "./store.js";

function applySnapshot(snap) {
  store.state = snap;
  store.error = null;
  render(applySnapshot);
  if (store.filters.tab === "memori") {
    refreshMemory();
  }
}

async function refreshMemory() {
  try {
    const m = await api.getMemory(store.mem.unit, store.mem.table, store.mem.start, store.mem.count);
    store.mem.data = m;
    renderMemoryMatrix();
  } catch (e) {
    store.error = e.message;
    render();
  }
}

function setFilter(patch) {
  store.filters = { ...store.filters, ...patch };
  writeUrlFilters(store.filters);
  render(applySnapshot);
  if (store.filters.tab === "memori") {
    refreshMemory();
  }
}

async function commitInlineEdit(id, rawVal) {
  store.editingId = null;
  const val = Number(rawVal);
  if (!Number.isFinite(val)) {
    render();
    return;
  }
  try {
    applySnapshot(await api.setValue(id, val));
  } catch (e) {
    store.error = e.message;
    render();
  }
}

document.addEventListener("DOMContentLoaded", async () => {
  bindDialogs(applySnapshot);

  document.getElementById("btn-add-tag").addEventListener("click", () => openTagDialog());
  document.getElementById("btn-settings").addEventListener("click", () => openSettingsDialog());
  document.getElementById("btn-fault-open").addEventListener("click", () => openSettingsDialog());
  document.getElementById("btn-banner-retry").addEventListener("click", async () => {
    try {
      applySnapshot(await api.getState());
    } catch (e) {
      store.error = e.message;
      render();
    }
  });

  document.getElementById("btn-export").addEventListener("click", () => {
    window.location.href = "/api/config/export";
  });
  document.getElementById("btn-template").addEventListener("click", () => {
    window.location.href = "/api/config/template";
  });
  document.getElementById("btn-import").addEventListener("click", () => {
    document.getElementById("import-file").click();
  });
  document.getElementById("import-file").addEventListener("change", async (ev) => {
    const file = ev.target.files?.[0];
    ev.target.value = "";
    if (!file) return;
    try {
      const parsed = JSON.parse(await file.text());
      applySnapshot(await api.importConfig(parsed));
    } catch (e) {
      store.error = e.message;
      render();
    }
  });

  for (const btn of document.querySelectorAll("[data-tab]")) {
    btn.addEventListener("click", () => setFilter({ tab: btn.dataset.tab }));
  }

  document.getElementById("unit-filter").addEventListener("click", (ev) => {
    const btn = ev.target.closest("[data-unit]");
    if (btn) setFilter({ unit: btn.dataset.unit });
  });

  document.getElementById("table-filter").addEventListener("change", (ev) => {
    setFilter({ table: ev.target.value });
  });

  document.getElementById("search-filter").addEventListener("input", (ev) => {
    setFilter({ q: ev.target.value.trim() });
  });

  document.getElementById("btn-empty-reset").addEventListener("click", () => {
    setFilter({ unit: "all", table: "all", q: "" });
  });

  document.getElementById("btn-clear-logs").addEventListener("click", async () => {
    applySnapshot(await api.clearLogs());
  });

  document.getElementById("mem-unit").addEventListener("change", (ev) => {
    store.mem.unit = Number(ev.target.value) || 1;
    refreshMemory();
  });
  document.getElementById("mem-table").addEventListener("change", (ev) => {
    store.mem.table = ev.target.value;
    refreshMemory();
  });
  document.getElementById("mem-start").addEventListener("change", (ev) => {
    store.mem.start = Math.max(0, Math.min(65535, Number(ev.target.value) || 0));
    refreshMemory();
  });
  document.getElementById("mem-prev").addEventListener("click", () => {
    store.mem.start = Math.max(0, store.mem.start - 64);
    document.getElementById("mem-start").value = store.mem.start;
    refreshMemory();
  });
  document.getElementById("mem-next").addEventListener("click", () => {
    store.mem.start = Math.min(65535 - 64, store.mem.start + 64);
    document.getElementById("mem-start").value = store.mem.start;
    refreshMemory();
  });

  document.getElementById("main").addEventListener("click", async (ev) => {
    const setBtn = ev.target.closest("[data-set-val]");
    if (setBtn) {
      applySnapshot(await api.setValue(Number(setBtn.dataset.setVal), Number(setBtn.dataset.val)));
      return;
    }

    const stepBtn = ev.target.closest("[data-step-val]");
    if (stepBtn) {
      const id = Number(stepBtn.dataset.stepVal);
      const tag = store.state?.tags.find((t) => t.id === id);
      if (tag) {
        applySnapshot(await api.setValue(id, Number((tag.value + Number(stepBtn.dataset.delta)).toFixed(4))));
      }
      return;
    }

    const startEdit = ev.target.closest("[data-start-edit]");
    if (startEdit) {
      store.editingId = Number(startEdit.dataset.startEdit);
      render();
      const inp = document.querySelector(`[data-inline-input="${store.editingId}"]`);
      if (inp) {
        inp.focus();
        inp.select();
      }
      return;
    }

    const simBtn = ev.target.closest("[data-toggle-sim]");
    if (simBtn) {
      applySnapshot(await api.toggleSim(Number(simBtn.dataset.toggleSim)));
      return;
    }

    const lrBtn = ev.target.closest("[data-set-lr]");
    if (lrBtn) {
      const wantLocal = lrBtn.dataset.mode === "local";
      const lrTarget = lrBtn.dataset.lrTarget;
      if (lrTarget) {
        const dt = lrBtn.dataset.lrDt;
        const inv = lrBtn.dataset.lrInv === "true";
        let val = wantLocal ? 0 : 1;
        if (dt === "dbi") {
          val = wantLocal ? 2 : 1;
        } else if (inv) {
          val = wantLocal ? 1 : 0;
        }
        applySnapshot(await api.setValue(Number(lrTarget), val));
      } else {
        const id = Number(lrBtn.dataset.setLr);
        const tag = store.state?.tags.find((t) => t.id === id);
        if (tag) {
          applySnapshot(await api.updateTag(id, { ...tag, local: wantLocal }));
        }
      }
      return;
    }

    const editBtn = ev.target.closest("[data-edit-tag]");
    if (editBtn) {
      const tag = store.state?.tags.find((t) => t.id === Number(editBtn.dataset.editTag));
      if (tag) openTagDialog(tag);
      return;
    }

    const delBtn = ev.target.closest("[data-del-tag]");
    if (delBtn) {
      const id = Number(delBtn.dataset.delTag);
      const tag = store.state?.tags.find((t) => t.id === id);
      applySnapshot(await api.deleteTag(id));
      if (tag) showUndoDelete(tag);
      return;
    }

    const cell = ev.target.closest("[data-cell-addr]");
    if (cell) {
      const tid = Number(cell.dataset.cellTag);
      if (tid) {
        const tag = store.state?.tags.find((t) => t.id === tid);
        if (tag) openTagDialog(tag);
      } else {
        openTagDialog(null, {
          unit_id: store.mem.unit,
          table: store.mem.table,
          address: Number(cell.dataset.cellAddr),
          data_type: store.mem.table === "coil" || store.mem.table === "discrete_input" ? "bool" : "uint16",
          role: store.mem.table === "coil" ? "breaker" : store.mem.table === "holding_register" ? "setpoint" : "telemetry",
        });
      }
    }
  });

  document.getElementById("main").addEventListener("change", async (ev) => {
    if (ev.target.tagName === "SELECT") ev.target.blur();
    const sel = ev.target.closest("[data-set-select]");
    if (sel) {
      applySnapshot(await api.setValue(Number(sel.dataset.setSelect), Number(sel.value)));
      return;
    }
    const exc = ev.target.closest("[data-set-exc]");
    if (exc) {
      applySnapshot(await api.setException(Number(exc.dataset.setExc), Number(exc.value)));
    }
  });

  document.getElementById("main").addEventListener("keydown", (ev) => {
    const inp = ev.target.closest("[data-inline-input]");
    if (!inp) return;
    if (ev.key === "Enter") {
      ev.preventDefault();
      commitInlineEdit(Number(inp.dataset.inlineInput), inp.value);
    } else if (ev.key === "Escape") {
      store.editingId = null;
      render();
    }
  });

  document.getElementById("main").addEventListener("focusout", (ev) => {
    if (ev.target.tagName === "SELECT" && store.state) setTimeout(() => render(applySnapshot), 0);
    const inp = ev.target.closest("[data-inline-input]");
    if (inp && store.editingId === Number(inp.dataset.inlineInput)) {
      commitInlineEdit(Number(inp.dataset.inlineInput), inp.value);
    }
  });

  try {
    applySnapshot(await api.getState());
  } catch (e) {
    store.error = e.message;
    render();
  }

  subscribeEvents(
    (snap) => applySnapshot(snap),
    (ok) => {
      store.connected = ok;
      if (store.state) render();
    }
  );
});
