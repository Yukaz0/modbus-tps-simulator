package state

import (
	"fmt"
	"modbus-simulator/internal/model"
	"sort"
)

func (a *App) MemorySlice(unitID uint8, table model.Table, start, count uint16) MemoryView {
	if count == 0 {
		count = 64
	}
	if count > 128 {
		count = 128
	}
	if uint32(start)+uint32(count) > 65536 {
		count = uint16(65536 - uint32(start))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := NowMs()
	u := a.unitLocked(unitID)
	cells := make([]MemoryCell, 0, count)
	for i := uint16(0); i < count; i++ {
		addr := start + i
		var raw uint16
		var hex string
		switch table {
		case model.TableCoil:
			if u.Coils[addr] {
				raw = 1
			}
			hex = fmt.Sprintf("%d", raw)
		case model.TableDiscreteInput:
			if u.Discrete[addr] {
				raw = 1
			}
			hex = fmt.Sprintf("%d", raw)
		case model.TableInputRegister:
			raw = u.InputRegs[addr]
			hex = fmt.Sprintf("%04X", raw)
		default:
			raw = u.HoldingRegs[addr]
			hex = fmt.Sprintf("%04X", raw)
		}
		var age int64 = -1
		if ts, ok := u.LastHit[hitKey(table, addr)]; ok && now-ts <= hitTTLms {
			age = now - ts
		}
		cell := MemoryCell{
			Address:  addr,
			Ref:      model.FormatRefAddress(table, addr),
			Raw:      raw,
			Hex:      hex,
			HitAgeMs: age,
		}
		for _, t := range a.Config.Tags {
			if t.Overlaps(unitID, table, addr, 1) {
				cell.TagID = t.ID
				cell.TagName = t.Name
				cell.Role = string(t.Role)
				cell.DataType = string(t.DataType)
				break
			}
		}
		cells = append(cells, cell)
	}
	return MemoryView{
		UnitID:   unitID,
		Table:    table,
		Start:    start,
		Count:    count,
		ServerMs: now,
		Cells:    cells,
	}
}

func (a *App) Snapshot() SnapshotResponse {
	a.mu.Lock()
	defer a.mu.Unlock()
	tags := make([]TagView, 0, len(a.Config.Tags))
	unitSet := map[uint8]struct{}{a.Config.Settings.DefaultUnitID: {}}
	for _, t := range a.Config.Tags {
		unitSet[t.UnitID] = struct{}{}
		u := a.unitLocked(t.UnitID)
		words := make([]string, 0, 4)
		if model.IsBitTable(t.Table) {
			var src *[65536]bool
			if t.Table == model.TableCoil {
				src = &u.Coils
			} else {
				src = &u.Discrete
			}
			bit := 0
			if src[t.Address] {
				bit = 1
			}
			words = append(words, fmt.Sprintf("%d", bit))
		} else {
			var regs *[65536]uint16
			if t.Table == model.TableInputRegister {
				regs = &u.InputRegs
			} else {
				regs = &u.HoldingRegs
			}
			cnt := int(model.RegisterCount(t.DataType))
			for i := 0; i < cnt && int(t.Address)+i < 65536; i++ {
				words = append(words, fmt.Sprintf("%04X", regs[int(t.Address)+i]))
			}
		}
		tags = append(tags, TagView{
			Tag:        t,
			RefAddress: model.FormatRefAddress(t.Table, t.Address),
			Words:      words,
			IsLocal:    a.IsLocalLocked(t),
		})
	}
	sort.Slice(tags, func(i, j int) bool {
		if tags[i].UnitID != tags[j].UnitID {
			return tags[i].UnitID < tags[j].UnitID
		}
		if tags[i].Table != tags[j].Table {
			return tags[i].Table < tags[j].Table
		}
		if tags[i].Address != tags[j].Address {
			return tags[i].Address < tags[j].Address
		}
		return tags[i].ID < tags[j].ID
	})
	units := make([]int, 0, len(unitSet))
	for uid := range unitSet {
		units = append(units, int(uid))
	}
	sort.Ints(units)

	clients := make([]ClientInfo, 0, len(a.Clients))
	for _, c := range a.Clients {
		clients = append(clients, *c)
	}
	sort.Slice(clients, func(i, j int) bool { return clients[i].Remote < clients[j].Remote })

	logs := make([]LogEntry, len(a.Logs))
	copy(logs, a.Logs)
	frames := make([]FrameEntry, len(a.Frames))
	copy(frames, a.Frames)

	return SnapshotResponse{
		Settings:    a.Config.Settings,
		Tags:        tags,
		Units:       units,
		Clients:     clients,
		Stats:       a.Stats,
		Running:     a.Running,
		ListenError: a.ListenError,
		LockedPort:  a.LockedPort,
		Logs:        logs,
		Frames:      frames,
		TPS:         a.TPS.Snapshot(),
		ServerMs:    NowMs(),
	}
}

func (a *App) UpdateSettings(s model.Settings) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Config.Settings = s
	a.unitLocked(s.DefaultUnitID)
	a.RebuildMemoryLocked()
	a.logLocked(true, "ui", fmt.Sprintf("Pengaturan slave diperbarui (%s:%d)", s.BindIP, s.Port))
	a.persistLocked()
}

func (a *App) Export() model.Export {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Config.ExportConfig()
}

func (a *App) ReplaceConfig(cfg model.Config) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, t := range a.timers {
		t.Stop()
		delete(a.timers, k)
	}
	a.Config = cfg
	a.RebuildMemoryLocked()
	a.logLocked(true, "ui", fmt.Sprintf("Import konfigurasi: %d tag", len(cfg.Tags)))
	a.persistLocked()
}

func (a *App) Touch() {
	a.mu.Lock()
	a.touchLocked()
	a.mu.Unlock()
}

func (a *App) BindIP() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Config.Settings.BindIP
}

func (a *App) PrimaryPort() uint16 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Config.Settings.Port
}

func (a *App) TotalPoints() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.Config.Tags)
}
