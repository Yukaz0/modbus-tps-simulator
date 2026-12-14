package state

import (
	"math"
	"modbus-simulator/internal/model"
	"modbus-simulator/internal/tps"
	"sync"
	"time"
)

const (
	maxLogs   = 250
	maxFrames = 150
	hitTTLms  = 2500
)

type UnitMemory struct {
	Coils       [65536]bool
	Discrete    [65536]bool
	InputRegs   [65536]uint16
	HoldingRegs [65536]uint16
	LastHit     map[uint32]int64
}

func newUnitMemory() *UnitMemory {
	return &UnitMemory{LastHit: make(map[uint32]int64)}
}

type LogEntry struct {
	TimeMs int64  `json:"time_ms"`
	OK     bool   `json:"ok"`
	Source string `json:"source"`
	Text   string `json:"text"`
}

type FrameEntry struct {
	ID         uint64 `json:"id"`
	TimeMs     int64  `json:"time_ms"`
	Remote     string `json:"remote"`
	UnitID     uint8  `json:"unit_id"`
	FC         uint8  `json:"fc"`
	FCName     string `json:"fc_name"`
	Address    uint16 `json:"address"`
	Quantity   uint16 `json:"quantity"`
	TxID       uint16 `json:"tx_id"`
	ReqHex     string `json:"req_hex"`
	RespHex    string `json:"resp_hex"`
	Exception  uint8  `json:"exception"`
	DurationUs int64  `json:"duration_us"`
	Write      bool   `json:"write"`
}

type ClientInfo struct {
	Remote      string `json:"remote"`
	ConnectedMs int64  `json:"connected_ms"`
	LastSeenMs  int64  `json:"last_seen_ms"`
	Requests    uint64 `json:"requests"`
}

type Stats struct {
	RxFrames   uint64 `json:"rx_frames"`
	TxFrames   uint64 `json:"tx_frames"`
	Exceptions uint64 `json:"exceptions"`
	Dropped    uint64 `json:"dropped"`
}

type TagView struct {
	model.Tag
	RefAddress string   `json:"ref_address"`
	Words      []string `json:"words"`
	IsLocal    bool     `json:"is_local"`
}

type SnapshotResponse struct {
	Settings    model.Settings `json:"settings"`
	Tags        []TagView      `json:"tags"`
	Units       []int          `json:"units"`
	Clients     []ClientInfo   `json:"clients"`
	Stats       Stats          `json:"stats"`
	Running     bool           `json:"running"`
	ListenError string         `json:"listen_error"`
	LockedPort  uint16         `json:"locked_port"`
	Logs        []LogEntry     `json:"logs"`
	Frames      []FrameEntry   `json:"frames"`
	TPS         tps.Status     `json:"tps"`
	ServerMs    int64          `json:"server_ms"`
}

type MemoryCell struct {
	Address  uint16 `json:"address"`
	Ref      string `json:"ref"`
	Raw      uint16 `json:"raw"`
	Hex      string `json:"hex"`
	TagID    uint64 `json:"tag_id,omitempty"`
	TagName  string `json:"tag_name,omitempty"`
	Role     string `json:"role,omitempty"`
	DataType string `json:"data_type,omitempty"`
	HitAgeMs int64  `json:"hit_age_ms"`
}

type MemoryView struct {
	UnitID   uint8        `json:"unit_id"`
	Table    model.Table  `json:"table"`
	Start    uint16       `json:"start"`
	Count    uint16       `json:"count"`
	ServerMs int64        `json:"server_ms"`
	Cells    []MemoryCell `json:"cells"`
}

type App struct {
	mu             sync.Mutex
	Config         model.Config
	Path           string
	LockedPort     uint16
	Units          map[uint8]*UnitMemory
	Clients        map[string]*ClientInfo
	Running        bool
	ListenError    string
	StopListener   func()
	Logs           []LogEntry
	Frames         []FrameEntry
	NextFrameID    uint64
	Stats          Stats
	subs           map[chan uint64]struct{}
	version        uint64
	timers         map[string]*time.Timer
	reqSeq         uint32
	Counters       *tps.Counters
	TPS            *tps.Engine
	bulkUnitID     uint8
	bulkTable      model.Table
	bulkAddrBase   uint16
	bulkDT         model.DataType
	bulkCount      int
	frameWindowTs  int64
	frameWindowCnt int
}

func NewApp(cfg model.Config, path string, lockedPort uint16) *App {
	if lockedPort != 0 {
		cfg.Settings.Port = lockedPort
	}
	counters := &tps.Counters{}
	a := &App{
		Config:     cfg,
		Path:       path,
		LockedPort: lockedPort,
		Units:      make(map[uint8]*UnitMemory),
		Clients:    make(map[string]*ClientInfo),
		subs:       make(map[chan uint64]struct{}),
		timers:     make(map[string]*time.Timer),
		Counters:   counters,
	}
	a.TPS = tps.NewEngine(a, counters)
	a.mu.Lock()
	a.RebuildMemoryLocked()
	a.mu.Unlock()
	return a
}

func NowMs() int64 {
	return time.Now().UnixMilli()
}

func (a *App) touchLocked() {
	a.version++
	for ch := range a.subs {
		select {
		case ch <- a.version:
		default:
		}
	}
}

func (a *App) Subscribe() (chan uint64, func()) {
	ch := make(chan uint64, 1)
	a.mu.Lock()
	a.subs[ch] = struct{}{}
	v := a.version
	a.mu.Unlock()
	select {
	case ch <- v:
	default:
	}
	unsub := func() {
		a.mu.Lock()
		delete(a.subs, ch)
		a.mu.Unlock()
	}
	return ch, unsub
}

func (a *App) unitLocked(unitID uint8) *UnitMemory {
	u, ok := a.Units[unitID]
	if !ok {
		u = newUnitMemory()
		a.Units[unitID] = u
	}
	return u
}

func (a *App) Unit(unitID uint8) *UnitMemory {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.unitLocked(unitID)
}

func tableCode(table model.Table) uint32 {
	switch table {
	case model.TableCoil:
		return 0
	case model.TableDiscreteInput:
		return 1
	case model.TableInputRegister:
		return 2
	default:
		return 3
	}
}

func hitKey(table model.Table, addr uint16) uint32 {
	return (tableCode(table) << 16) | uint32(addr)
}

func (a *App) RecordHitLocked(unitID uint8, table model.Table, start, qty uint16) {
	u := a.unitLocked(unitID)
	now := NowMs()
	if len(u.LastHit) > 2048 {
		for k, ts := range u.LastHit {
			if now-ts > hitTTLms {
				delete(u.LastHit, k)
			}
		}
	}
	end := uint32(start) + uint32(qty)
	if end > 65536 {
		end = 65536
	}
	for addr := uint32(start); addr < end; addr++ {
		u.LastHit[hitKey(table, uint16(addr))] = now
	}
}

func (a *App) ProjectTagLocked(t model.Tag) {
	u := a.unitLocked(t.UnitID)
	if model.IsBitTable(t.Table) {
		var dst *[65536]bool
		if t.Table == model.TableCoil {
			dst = &u.Coils
		} else {
			dst = &u.Discrete
		}
		if t.DataType == model.TypeDBI {
			v := int(math.Round(t.Value)) & 0x03
			dst[t.Address] = (v & 0x01) != 0
			if int(t.Address)+1 < 65536 {
				dst[t.Address+1] = (v & 0x02) != 0
			}
			return
		}
		on := t.Value != 0
		if t.Invert {
			on = !on
		}
		dst[t.Address] = on
		return
	}
	var regs *[65536]uint16
	if t.Table == model.TableInputRegister {
		regs = &u.InputRegs
	} else {
		regs = &u.HoldingRegs
	}
	if t.BitOffset != nil {
		regs[t.Address] = model.ApplyRegisterBits(regs[t.Address], t.DataType, *t.BitOffset, t.Value, t.Invert)
		return
	}
	order := t.EffectiveWordOrder(a.Config.Settings.WordOrder)
	words := model.EncodeWords(t.Value, t.DataType, order, t.Scale, t.Offset)
	for i, w := range words {
		if int(t.Address)+i < 65536 {
			regs[int(t.Address)+i] = w
		}
	}
}

func (a *App) RebuildMemoryLocked() {
	a.Units = make(map[uint8]*UnitMemory)
	a.unitLocked(a.Config.Settings.DefaultUnitID)
	for _, t := range a.Config.Tags {
		a.ProjectTagLocked(t)
	}
}

func (a *App) logLocked(ok bool, source, text string) {
	entry := LogEntry{
		TimeMs: NowMs(),
		OK:     ok,
		Source: source,
		Text:   text,
	}
	a.Logs = append([]LogEntry{entry}, a.Logs...)
	if len(a.Logs) > maxLogs {
		a.Logs = a.Logs[:maxLogs]
	}
	a.touchLocked()
}

func (a *App) Log(ok bool, source, text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logLocked(ok, source, text)
}

func (a *App) persistLocked() {
	if a.Path != "" {
		_ = a.Config.SaveAtomic(a.Path)
	}
}

func (a *App) Persist() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.persistLocked()
}

func (a *App) findTagIndexLocked(id uint64) int {
	for i := range a.Config.Tags {
		if a.Config.Tags[i].ID == id {
			return i
		}
	}
	return -1
}

func (a *App) findTagByAddrLocked(unitID uint8, table model.Table, addr uint16, bitOff *uint8) int {
	for i, t := range a.Config.Tags {
		if t.UnitID != unitID || t.Table != table || t.Address != addr {
			continue
		}
		if bitOff == nil && t.BitOffset == nil {
			return i
		}
		if bitOff != nil && t.BitOffset != nil && *bitOff == *t.BitOffset {
			return i
		}
	}
	return -1
}

func (a *App) IsLocalLocked(t model.Tag) bool {
	if t.LR != nil {
		idx := a.findTagByAddrLocked(t.UnitID, t.LR.Table, t.LR.Address, t.LR.BitOffset)
		if idx >= 0 {
			lr := a.Config.Tags[idx]
			if lr.DataType == model.TypeDBI {
				return lr.Value == 2
			}
			return (lr.Value == 0) != lr.Invert
		}
	}
	return t.Local
}
