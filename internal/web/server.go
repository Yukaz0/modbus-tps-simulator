package web

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"modbus-simulator/internal/model"
	"modbus-simulator/internal/slave"
	"modbus-simulator/internal/state"
	"modbus-simulator/internal/tps"
)

//go:embed static
var staticFS embed.FS

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func parseID(r *http.Request) (uint64, error) {
	return strconv.ParseUint(r.PathValue("id"), 10, 64)
}

type createTagReq struct {
	model.TagInput
	AutoCreateFeedback bool `json:"auto_create_feedback"`
}

type valueReq struct {
	Value float64 `json:"value"`
}

type exceptionReq struct {
	Exception uint8 `json:"exception"`
}

type burstReq struct {
	Count int `json:"count"`
}

type importRow struct {
	Address   int    `json:"address"`
	Name      string `json:"name"`
	TagType   string `json:"tag_type"`
	DataType  string `json:"data_type"`
	UnitID    uint8  `json:"unit_id"`
	IDSlave   uint8  `json:"id_slave"`
	Unit      string `json:"unit"`
	WordOrder string `json:"word_order"`
}

func mapImportRow(row importRow, defaultUnit uint8) model.TagInput {
	uid := row.UnitID
	if uid == 0 {
		uid = row.IDSlave
	}
	if uid == 0 {
		uid = defaultUnit
	}
	if uid == 0 {
		uid = 1
	}

	table := model.TableHoldingRegister
	role := model.RoleTelemetry
	addr := row.Address

	switch strings.ToUpper(strings.TrimSpace(row.TagType)) {
	case "COIL", "COIL_STATUS", "0X":
		table = model.TableCoil
		role = model.RoleBreaker
	case "DISCRETE INPUT", "DISCRETE_INPUTS", "1X":
		table = model.TableDiscreteInput
		role = model.RoleSignal
		if addr >= 100000 {
			addr -= 100000
		} else if addr >= 10000 {
			addr -= 10000
		}
	case "INPUT REGISTER", "INPUT_REGISTER", "3X":
		table = model.TableInputRegister
		role = model.RoleTelemetry
		if addr >= 300000 {
			addr -= 300000
		} else if addr >= 30000 {
			addr -= 30000
		}
	case "HOLDING REGISTER", "HOLDING_REGISTER", "4X":
		table = model.TableHoldingRegister
		role = model.RoleSetpoint
		if addr >= 400000 {
			addr -= 400000
		} else if addr >= 40000 {
			addr -= 40000
		}
	}

	dt := model.TypeUint16
	switch strings.ToUpper(strings.TrimSpace(row.DataType)) {
	case "BOOL", "DIGITAL":
		dt = model.TypeBool
	case "DBI", "DOUBLE_BIT":
		dt = model.TypeDBI
	case "INT16":
		dt = model.TypeInt16
	case "UINT16":
		dt = model.TypeUint16
	case "INT32":
		dt = model.TypeInt32
	case "UINT32":
		dt = model.TypeUint32
	case "FLOAT32", "FLOAT":
		dt = model.TypeFloat32
	case "INT64":
		dt = model.TypeInt64
	case "UINT64":
		dt = model.TypeUint64
	case "FLOAT64", "DOUBLE":
		dt = model.TypeFloat64
	}
	if model.IsBitTable(table) && dt != model.TypeDBI {
		dt = model.TypeBool
	}
	name := strings.TrimSpace(row.Name)
	if name == "" {
		name = fmt.Sprintf("Tag %s %d", table, addr)
	}
	return model.TagInput{
		UnitID:    uid,
		Role:      role,
		Table:     table,
		Address:   uint16(addr),
		DataType:  dt,
		WordOrder: strings.ToUpper(strings.TrimSpace(row.WordOrder)),
		Name:      name,
		Unit:      row.Unit,
		Value:     0,
		Scale:     1,
	}
}

func decodeImport(raw []byte, current model.Settings) (model.Export, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err == nil {
		if _, hasTags := probe["tags"]; hasTags {
			var exp model.Export
			if err := json.Unmarshal(raw, &exp); err != nil {
				return model.Export{}, err
			}
			return exp, nil
		}
		if dataRaw, hasData := probe["data"]; hasData {
			var rows []importRow
			if err := json.Unmarshal(dataRaw, &rows); err != nil {
				return model.Export{}, err
			}
			tags := make([]model.TagInput, 0, len(rows))
			for _, r := range rows {
				tags = append(tags, mapImportRow(r, current.DefaultUnitID))
			}
			return model.Export{Settings: current, Tags: tags}, nil
		}
	}
	var rows []importRow
	if err := json.Unmarshal(raw, &rows); err == nil && len(rows) > 0 {
		tags := make([]model.TagInput, 0, len(rows))
		for _, r := range rows {
			tags = append(tags, mapImportRow(r, current.DefaultUnitID))
		}
		return model.Export{Settings: current, Tags: tags}, nil
	}
	return model.Export{}, fmt.Errorf("format JSON import tidak dikenali")
}

func Handler(app *state.App) http.Handler {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	fileSrv := http.FileServer(http.FS(sub))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		b, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			http.Error(w, "index missing", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	})

	mux.HandleFunc("GET /static/{path...}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.StripPrefix("/static/", fileSrv).ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /css/{path...}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		fileSrv.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /js/{path...}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		fileSrv.ServeHTTP(w, r)
	})

	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")

		ch, unsub := app.Subscribe()
		defer unsub()

		send := func() bool {
			b, err := json.Marshal(app.Snapshot())
			if err != nil {
				return false
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return false
			}
			flusher.Flush()
			return true
		}

		if !send() {
			return
		}
		keepalive := time.NewTicker(20 * time.Second)
		defer keepalive.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case <-ch:
				time.Sleep(45 * time.Millisecond)
				select {
				case <-ch:
				default:
				}
				if !send() {
					return
				}
			case <-keepalive.C:
				if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	})

	mux.HandleFunc("GET /api/memory", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		uid := uint8(1)
		if v, err := strconv.Atoi(q.Get("unit")); err == nil && v >= 1 && v <= 247 {
			uid = uint8(v)
		}
		table := model.Table(q.Get("table"))
		switch table {
		case model.TableCoil, model.TableDiscreteInput, model.TableInputRegister, model.TableHoldingRegister:
		default:
			table = model.TableHoldingRegister
		}
		start := uint16(0)
		if v, err := strconv.Atoi(q.Get("start")); err == nil && v >= 0 && v <= 65535 {
			start = uint16(v)
		}
		count := uint16(64)
		if v, err := strconv.Atoi(q.Get("count")); err == nil && v >= 1 && v <= 128 {
			count = uint16(v)
		}
		writeJSON(w, http.StatusOK, app.MemorySlice(uid, table, start, count))
	})

	mux.HandleFunc("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		var s model.Settings
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			writeErr(w, http.StatusBadRequest, "payload JSON tidak valid")
			return
		}
		if err := s.Validate(); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		snap := app.Snapshot()
		if snap.LockedPort != 0 {
			s.Port = snap.LockedPort
		}
		needRestart := s.BindIP != snap.Settings.BindIP || s.Port != snap.Settings.Port
		app.UpdateSettings(s)
		if needRestart {
			if err := slave.Restart(app); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("POST /api/tags", func(w http.ResponseWriter, r *http.Request) {
		var req createTagReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "payload tag tidak valid")
			return
		}
		if _, err := app.CreateTag(req.TagInput, req.AutoCreateFeedback); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("PUT /api/tags/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "ID tag tidak valid")
			return
		}
		var input model.TagInput
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeErr(w, http.StatusBadRequest, "payload tag tidak valid")
			return
		}
		if err := app.UpdateTag(id, input); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("DELETE /api/tags/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "ID tag tidak valid")
			return
		}
		if _, err := app.DeleteTag(id); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("POST /api/tags/{id}/value", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "ID tag tidak valid")
			return
		}
		var req valueReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "payload nilai tidak valid")
			return
		}
		if err := app.SetTagValue(id, req.Value, "ui"); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("POST /api/tags/{id}/exception", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "ID tag tidak valid")
			return
		}
		var req exceptionReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "payload exception tidak valid")
			return
		}
		if err := app.SetTagException(id, req.Exception); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("POST /api/tags/{id}/sim", func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "ID tag tidak valid")
			return
		}
		if err := app.ToggleTagSim(id); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("DELETE /api/logs", func(w http.ResponseWriter, r *http.Request) {
		app.ClearLogs()
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("POST /api/tps/start", func(w http.ResponseWriter, r *http.Request) {
		var cfg tps.Config
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			writeErr(w, http.StatusBadRequest, "payload konfigurasi TPS tidak valid")
			return
		}
		if err := app.TPS.Start(cfg); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("POST /api/tps/stop", func(w http.ResponseWriter, r *http.Request) {
		app.TPS.Stop()
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("POST /api/tps/burst", func(w http.ResponseWriter, r *http.Request) {
		var req burstReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Count <= 0 {
			req.Count = 5000
		}
		if _, err := app.TPS.Burst(req.Count); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	mux.HandleFunc("GET /api/config/export", func(w http.ResponseWriter, r *http.Request) {
		exp := app.Export()
		b, err := json.MarshalIndent(exp, "", "  ")
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=\"simulator-modbus-rtu.json\"")
		_, _ = w.Write(append(b, '\n'))
	})

	mux.HandleFunc("GET /api/config/template", func(w http.ResponseWriter, r *http.Request) {
		b, err := fs.ReadFile(sub, "import-template.json")
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "template missing")
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=\"template-import-simulator-modbus.json\"")
		_, _ = w.Write(b)
	})

	mux.HandleFunc("POST /api/config/import", func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			writeErr(w, http.StatusBadRequest, "berkas JSON tidak valid")
			return
		}
		cur := app.Snapshot()
		exp, err := decodeImport(raw, cur.Settings)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		cfg, err := model.ImportConfig(exp)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if cur.LockedPort != 0 {
			cfg.Settings.Port = cur.LockedPort
		}
		needRestart := cfg.Settings.BindIP != cur.Settings.BindIP || cfg.Settings.Port != cur.Settings.Port
		app.ReplaceConfig(cfg)
		if needRestart {
			if err := slave.Restart(app); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		writeJSON(w, http.StatusOK, app.Snapshot())
	})

	return mux
}
