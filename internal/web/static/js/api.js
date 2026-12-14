async function req(method, url, body) {
  const opts = { method, headers: {} };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(url, opts);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return data;
}

export const api = {
  getState: () => req("GET", "/api/state"),
  getMemory: (unit, table, start, count) =>
    req("GET", `/api/memory?unit=${encodeURIComponent(unit)}&table=${encodeURIComponent(table)}&start=${encodeURIComponent(start)}&count=${encodeURIComponent(count)}`),
  saveSettings: (payload) => req("POST", "/api/settings", payload),
  createTag: (payload) => req("POST", "/api/tags", payload),
  updateTag: (id, payload) => req("PUT", `/api/tags/${id}`, payload),
  deleteTag: (id) => req("DELETE", `/api/tags/${id}`),
  setValue: (id, value) => req("POST", `/api/tags/${id}/value`, { value }),
  setException: (id, exception) => req("POST", `/api/tags/${id}/exception`, { exception }),
  toggleSim: (id) => req("POST", `/api/tags/${id}/sim`),
  clearLogs: () => req("DELETE", "/api/logs"),
  importConfig: (payload) => req("POST", "/api/config/import", payload),
  startTps: (payload) => req("POST", "/api/tps/start", payload),
  stopTps: () => req("POST", "/api/tps/stop", {}),
  burstTps: (count) => req("POST", "/api/tps/burst", { count }),
};

export function subscribeEvents(onSnapshot, onStatus) {
  const es = new EventSource("/api/events");
  es.onopen = () => onStatus(true);
  es.onerror = () => onStatus(false);
  es.onmessage = (ev) => {
    try {
      const snap = JSON.parse(ev.data);
      onStatus(true);
      onSnapshot(snap);
    } catch (_) {
    }
  };
  return es;
}
