export const TABLE_SHORT = {
  coil: "0x Coil",
  discrete_input: "1x Discrete",
  input_register: "3x Input",
  holding_register: "4x Holding",
};

export const ROLE_LABEL = {
  breaker: "Breaker",
  signal: "Telesignal",
  telemetry: "Telemetry",
  counter: "Counter",
  setpoint: "Setpoint",
};

export const EXC_LABEL = {
  0: "Normal",
  2: "Ex 02 Alamat",
  3: "Ex 03 Nilai",
  4: "Ex 04 Gagal",
  6: "Ex 06 Sibuk",
};

export function readUrlFilters() {
  const sp = new URLSearchParams(window.location.search);
  const tab = sp.get("tab");
  const unit = sp.get("unit") || "all";
  const table = sp.get("table") || "all";
  const q = sp.get("q") || "";
  return {
    tab: ["operasi", "memori", "frame", "tps"].includes(tab) ? tab : "operasi",
    unit,
    table,
    q,
  };
}

export function writeUrlFilters(filters) {
  const sp = new URLSearchParams();
  if (filters.tab && filters.tab !== "operasi") sp.set("tab", filters.tab);
  if (filters.unit && filters.unit !== "all") sp.set("unit", filters.unit);
  if (filters.table && filters.table !== "all") sp.set("table", filters.table);
  if (filters.q) sp.set("q", filters.q);
  const qs = sp.toString();
  const next = qs ? `${window.location.pathname}?${qs}` : window.location.pathname;
  window.history.replaceState(null, "", next);
}

export const store = {
  state: null,
  connected: false,
  error: null,
  filters: readUrlFilters(),
  mem: {
    unit: 1,
    table: "holding_register",
    start: 0,
    count: 64,
    data: null,
  },
  editingId: null,
  undoTimer: null,
  deletedTag: null,
  tracePaused: false,
  frozenHistory: null,
};

export function esc(val) {
  return String(val ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

export function findTagByAddr(unitId, table, addr, bitOff) {
  if (!store.state) return null;
  return store.state.tags.find((t) => {
    if (t.unit_id !== unitId || t.table !== table || t.address !== addr) return false;
    if (bitOff == null && t.bit_offset == null) return true;
    return t.bit_offset === bitOff;
  }) || null;
}

export function formatRef(table, addr) {
  const n = Number(addr) || 0;
  const bases = { coil: 0, discrete_input: 10000, input_register: 30000, holding_register: 40000 };
  const base = bases[table] ?? 0;
  if (n >= 9999) return String(base * 10 + n + 1).padStart(6, "0");
  return String(base + n + 1).padStart(5, "0");
}

export function formatTime(ms) {
  const d = new Date(ms);
  return d.toLocaleTimeString("id-ID", { hour12: false }) + "." + String(d.getMilliseconds()).padStart(3, "0");
}
