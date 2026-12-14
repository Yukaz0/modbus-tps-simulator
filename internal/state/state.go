package state

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"sync"
	"time"

	"modbus-simulator/internal/model"
	"modbus-simulator/internal/tps"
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

func (a *App) SetRunning(running bool, listenErr string, stopFn func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Running = running
	a.ListenError = listenErr
	a.StopListener = stopFn
	a.touchLocked()
}

func (a *App) StopActiveListener() {
	a.mu.Lock()
	fn := a.StopListener
	a.StopListener = nil
	a.Running = false
	a.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (a *App) RegisterClient(remote string) {
	a.Counters.ConnectionsOpen.Add(1)
	a.mu.Lock()
	defer a.mu.Unlock()
	now := NowMs()
	a.Clients[remote] = &ClientInfo{
		Remote:      remote,
		ConnectedMs: now,
		LastSeenMs:  now,
	}
	a.logLocked(true, "tcp", fmt.Sprintf("Master terhubung dari %s", remote))
}

func (a *App) UnregisterClient(remote string) {
	a.Counters.ConnectionsOpen.Add(-1)
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.Clients, remote)
	a.logLocked(true, "tcp", fmt.Sprintf("Master terputus dari %s", remote))
}

func (a *App) NextRequestControl() (delayMs uint32, drop bool, offline bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reqSeq++
	s := a.Config.Settings
	if s.Offline {
		return 0, true, true
	}
	if s.DropEveryN > 0 && (a.reqSeq%s.DropEveryN) == 0 {
		return s.ResponseDelayMs, true, false
	}
	return s.ResponseDelayMs, false, false
}

func (a *App) RecordFrame(remote string, unitID uint8, fc uint8, fcName string, addr, qty, txID uint16, reqHex, respHex string, exc uint8, durUs int64, write bool, dropped bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := NowMs()
	if c, ok := a.Clients[remote]; ok {
		c.LastSeenMs = now
		c.Requests++
	}
	a.Stats.RxFrames++
	if dropped {
		a.Stats.Dropped++
	} else {
		a.Stats.TxFrames++
	}
	if exc != 0 {
		a.Stats.Exceptions++
	}
	if now-a.frameWindowTs >= 1000 {
		a.frameWindowTs = now
		a.frameWindowCnt = 0
	}
	a.frameWindowCnt++
	if a.TPS != nil && a.TPS.IsRunning() && a.frameWindowCnt > 25 && exc == 0 && !write {
		return
	}
	a.NextFrameID++
	entry := FrameEntry{
		ID:         a.NextFrameID,
		TimeMs:     now,
		Remote:     remote,
		UnitID:     unitID,
		FC:         fc,
		FCName:     fcName,
		Address:    addr,
		Quantity:   qty,
		TxID:       txID,
		ReqHex:     reqHex,
		RespHex:    respHex,
		Exception:  exc,
		DurationUs: durUs,
		Write:      write,
	}
	a.Frames = append([]FrameEntry{entry}, a.Frames...)
	if len(a.Frames) > maxFrames {
		a.Frames = a.Frames[:maxFrames]
	}
	a.touchLocked()
}

func (a *App) CheckRead(unitID uint8, table model.Table, start, qty uint16) (uint8, []bool, []uint16) {
	a.Counters.PollRequests.Add(1)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range a.Config.Tags {
		if t.Exception != 0 && t.Overlaps(unitID, table, start, qty) {
			a.RecordHitLocked(unitID, table, start, qty)
			a.Counters.ExceptionResponses.Add(1)
			return t.Exception, nil, nil
		}
	}
	if a.Config.Settings.UnmappedPolicy == "exception_02" {
		end := uint32(start) + uint32(qty)
		for addr := uint32(start); addr < end; addr++ {
			covered := false
			for _, t := range a.Config.Tags {
				if t.Overlaps(unitID, table, uint16(addr), 1) {
					covered = true
					break
				}
			}
			if !covered && a.bulkCoversLocked(unitID, table, uint16(addr)) {
				covered = true
			}
			if !covered {
				a.Counters.ExceptionResponses.Add(1)
				return 0x02, nil, nil
			}
		}
	}
	a.RecordHitLocked(unitID, table, start, qty)
	if model.IsBitTable(table) {
		a.Counters.DeliveredValues.Add(uint64(qty))
	} else if a.bulkCount > 0 && a.bulkDT == model.TypeFloat32 && unitID == a.bulkUnitID && table == a.bulkTable {
		deliv := uint64(qty / 2)
		if deliv == 0 {
			deliv = 1
		}
		a.Counters.DeliveredValues.Add(deliv)
	} else {
		a.Counters.DeliveredValues.Add(uint64(qty))
	}
	u := a.unitLocked(unitID)
	switch table {
	case model.TableCoil:
		bits := make([]bool, qty)
		for i := uint16(0); i < qty; i++ {
			bits[i] = u.Coils[int(start)+int(i)]
		}
		return 0, bits, nil
	case model.TableDiscreteInput:
		bits := make([]bool, qty)
		for i := uint16(0); i < qty; i++ {
			bits[i] = u.Discrete[int(start)+int(i)]
		}
		return 0, bits, nil
	case model.TableInputRegister:
		regs := make([]uint16, qty)
		for i := uint16(0); i < qty; i++ {
			regs[i] = u.InputRegs[int(start)+int(i)]
		}
		return 0, nil, regs
	default:
		regs := make([]uint16, qty)
		for i := uint16(0); i < qty; i++ {
			regs[i] = u.HoldingRegs[int(start)+int(i)]
		}
		return 0, nil, regs
	}
}

func (a *App) scheduleTimerLocked(key string, d time.Duration, fn func()) {
	if old, ok := a.timers[key]; ok {
		old.Stop()
	}
	a.timers[key] = time.AfterFunc(d, func() {
		a.mu.Lock()
		delete(a.timers, key)
		a.mu.Unlock()
		fn()
	})
}

func (a *App) triggerFeedbackLocked(src model.Tag, targetVal float64, isClose bool) {
	if src.Feedback == nil {
		return
	}
	fb := *src.Feedback
	idx := a.findTagByAddrLocked(src.UnitID, fb.Table, fb.Address, fb.BitOffset)
	if idx < 0 {
		return
	}
	fbTag := a.Config.Tags[idx]
	var finalVal float64
	if src.Role == model.RoleSetpoint {
		nv, err := model.NormalizeValue(fbTag.DataType, targetVal)
		if err != nil {
			return
		}
		finalVal = nv
	} else {
		if fbTag.DataType == model.TypeDBI {
			if isClose {
				finalVal = 2
			} else {
				finalVal = 1
			}
		} else {
			if isClose {
				finalVal = 1
			} else {
				finalVal = 0
			}
		}
	}
	if src.Role == model.RoleBreaker && fbTag.DataType == model.TypeDBI && fb.TravelMs > 0 {
		a.Config.Tags[idx].Value = 0
		a.ProjectTagLocked(a.Config.Tags[idx])
		a.logLocked(true, "feedback", fmt.Sprintf("%s[u%d:%d] transisi INTERMEDIATE (00)", fbTag.Name, fbTag.UnitID, fbTag.Address))
	}
	if fb.TravelMs == 0 {
		a.Config.Tags[idx].Value = finalVal
		a.ProjectTagLocked(a.Config.Tags[idx])
		a.logLocked(true, "feedback", fmt.Sprintf("%s[u%d:%d] = %g", fbTag.Name, fbTag.UnitID, fbTag.Address, finalVal))
		return
	}
	timerKey := fmt.Sprintf("fb:%d", fbTag.ID)
	a.scheduleTimerLocked(timerKey, time.Duration(fb.TravelMs)*time.Millisecond, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		pos := a.findTagIndexLocked(fbTag.ID)
		if pos < 0 {
			return
		}
		a.Config.Tags[pos].Value = finalVal
		a.ProjectTagLocked(a.Config.Tags[pos])
		a.logLocked(true, "feedback", fmt.Sprintf("%s[u%d:%d] selesai = %g", a.Config.Tags[pos].Name, a.Config.Tags[pos].UnitID, a.Config.Tags[pos].Address, finalVal))
		a.persistLocked()
	})
}

func (a *App) decodeTagFromUnitLocked(t model.Tag, u *UnitMemory) float64 {
	if model.IsBitTable(t.Table) {
		var src *[65536]bool
		if t.Table == model.TableCoil {
			src = &u.Coils
		} else {
			src = &u.Discrete
		}
		if t.DataType == model.TypeDBI {
			b0 := 0
			if src[t.Address] {
				b0 = 1
			}
			b1 := 0
			if int(t.Address)+1 < 65536 && src[t.Address+1] {
				b1 = 2
			}
			return float64(b0 | b1)
		}
		on := src[t.Address]
		if t.Invert {
			on = !on
		}
		if on {
			return 1
		}
		return 0
	}
	var regs *[65536]uint16
	if t.Table == model.TableInputRegister {
		regs = &u.InputRegs
	} else {
		regs = &u.HoldingRegs
	}
	if t.BitOffset != nil {
		return model.ExtractRegisterBits(regs[t.Address], t.DataType, *t.BitOffset, t.Invert)
	}
	cnt := int(model.RegisterCount(t.DataType))
	words := make([]uint16, cnt)
	for i := 0; i < cnt && int(t.Address)+i < 65536; i++ {
		words[i] = regs[int(t.Address)+i]
	}
	order := t.EffectiveWordOrder(a.Config.Settings.WordOrder)
	return model.DecodeWords(words, t.DataType, order, t.Scale, t.Offset)
}

func (a *App) HandleMasterWrite(unitID uint8, table model.Table, start, qty uint16, writeFn func(*UnitMemory)) uint8 {
	a.Counters.WriteRequests.Add(1)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range a.Config.Tags {
		if t.Exception != 0 && t.Overlaps(unitID, table, start, qty) {
			a.RecordHitLocked(unitID, table, start, qty)
			a.logLocked(false, "fault", fmt.Sprintf("Master write u%d %s[%d] ditolak fault 0x%02X", unitID, table, start, t.Exception))
			return t.Exception
		}
	}
	for _, t := range a.Config.Tags {
		if (t.Role == model.RoleBreaker || t.Role == model.RoleSetpoint) && t.Overlaps(unitID, table, start, qty) {
			if a.IsLocalLocked(t) {
				exc := a.Config.Settings.LocalRejectException
				if exc == 0 {
					exc = 4
				}
				a.RecordHitLocked(unitID, table, start, qty)
				a.logLocked(false, "interlock", fmt.Sprintf("Tolak write master ke %s (mode LOKAL, Ex 0x%02X)", t.Name, exc))
				return exc
			}
		}
	}
	u := a.unitLocked(unitID)
	writeFn(u)
	a.RecordHitLocked(unitID, table, start, qty)

	for i := range a.Config.Tags {
		t := a.Config.Tags[i]
		if !t.Overlaps(unitID, table, start, qty) {
			continue
		}
		if t.Role == model.RoleBreaker && t.CloseAddress != nil {
			hitClose := uint32(*t.CloseAddress) >= uint32(start) && uint32(*t.CloseAddress) < uint32(start)+uint32(qty)
			hitOpen := uint32(t.Address) >= uint32(start) && uint32(t.Address) < uint32(start)+uint32(qty)
			if hitClose {
				isOn := (table == model.TableCoil && u.Coils[*t.CloseAddress]) || (table == model.TableHoldingRegister && u.HoldingRegs[*t.CloseAddress] != 0)
				if isOn {
					a.Config.Tags[i].Value = 1
					a.logLocked(true, "master", fmt.Sprintf("Master CLOSE 2-addr %s[u%d:%d]", t.Name, unitID, *t.CloseAddress))
					a.triggerFeedbackLocked(a.Config.Tags[i], 1, true)
					if t.PulseMs > 0 {
						tagID := t.ID
						closeAddr := *t.CloseAddress
						a.scheduleTimerLocked(fmt.Sprintf("pulse:c:%d", tagID), time.Duration(t.PulseMs)*time.Millisecond, func() {
							a.mu.Lock()
							defer a.mu.Unlock()
							mem := a.unitLocked(unitID)
							if table == model.TableCoil {
								mem.Coils[closeAddr] = false
							} else {
								mem.HoldingRegs[closeAddr] = 0
							}
							a.touchLocked()
						})
					}
				}
			}
			if hitOpen {
				isOn := (table == model.TableCoil && u.Coils[t.Address]) || (table == model.TableHoldingRegister && u.HoldingRegs[t.Address] != 0)
				if isOn {
					a.Config.Tags[i].Value = 0
					a.logLocked(true, "master", fmt.Sprintf("Master OPEN 2-addr %s[u%d:%d]", t.Name, unitID, t.Address))
					a.triggerFeedbackLocked(a.Config.Tags[i], 0, false)
					if t.PulseMs > 0 {
						tagID := t.ID
						openAddr := t.Address
						a.scheduleTimerLocked(fmt.Sprintf("pulse:o:%d", tagID), time.Duration(t.PulseMs)*time.Millisecond, func() {
							a.mu.Lock()
							defer a.mu.Unlock()
							mem := a.unitLocked(unitID)
							if table == model.TableCoil {
								mem.Coils[openAddr] = false
							} else {
								mem.HoldingRegs[openAddr] = 0
							}
							a.touchLocked()
						})
					}
				}
			}
			continue
		}

		newVal := a.decodeTagFromUnitLocked(t, u)
		a.Config.Tags[i].Value = newVal
		if t.Role == model.RoleBreaker {
			isClose := newVal == t.EffectiveCloseValue()
			if t.Table == model.TableCoil {
				isClose = newVal != 0
			}
			action := "OPEN"
			if isClose {
				action = "CLOSE"
			}
			a.logLocked(true, "master", fmt.Sprintf("Master %s %s[u%d:%d] = %g", action, t.Name, unitID, t.Address, newVal))
			a.triggerFeedbackLocked(a.Config.Tags[i], newVal, isClose)
		} else if t.Role == model.RoleSetpoint {
			a.logLocked(true, "master", fmt.Sprintf("Master setpoint %s[u%d:%d] = %g %s", t.Name, unitID, t.Address, newVal, t.Unit))
			a.triggerFeedbackLocked(a.Config.Tags[i], newVal, false)
		} else {
			a.logLocked(true, "master", fmt.Sprintf("Master write %s[u%d:%d] = %g", t.Name, unitID, t.Address, newVal))
		}
	}
	a.persistLocked()
	a.touchLocked()
	return 0
}

func (a *App) SetTagValue(id uint64, val float64, source string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.findTagIndexLocked(id)
	if idx < 0 {
		return fmt.Errorf("tag tidak ditemukan")
	}
	nv, err := model.NormalizeValue(a.Config.Tags[idx].DataType, val)
	if err != nil {
		return err
	}
	a.Config.Tags[idx].Value = nv
	a.ProjectTagLocked(a.Config.Tags[idx])
	t := a.Config.Tags[idx]
	a.logLocked(true, source, fmt.Sprintf("%s[u%d:%d] = %g %s", t.Name, t.UnitID, t.Address, nv, t.Unit))
	a.persistLocked()
	return nil
}

func (a *App) SetTagException(id uint64, exc uint8) error {
	switch exc {
	case 0, 2, 3, 4, 6:
	default:
		return fmt.Errorf("kode exception harus 0, 2, 3, 4, atau 6")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.findTagIndexLocked(id)
	if idx < 0 {
		return fmt.Errorf("tag tidak ditemukan")
	}
	a.Config.Tags[idx].Exception = exc
	t := a.Config.Tags[idx]
	if exc == 0 {
		a.logLocked(true, "ui", fmt.Sprintf("Fault %s[u%d:%d] dinormalkan", t.Name, t.UnitID, t.Address))
	} else {
		a.logLocked(false, "ui", fmt.Sprintf("Fault %s[u%d:%d] aktif: Ex 0x%02X", t.Name, t.UnitID, t.Address, exc))
	}
	a.persistLocked()
	return nil
}

func (a *App) ToggleTagSim(id uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.findTagIndexLocked(id)
	if idx < 0 {
		return fmt.Errorf("tag tidak ditemukan")
	}
	t := &a.Config.Tags[idx]
	if t.Sim != nil {
		t.Sim = nil
		a.logLocked(true, "ui", fmt.Sprintf("Simulasi %s dimatikan", t.Name))
	} else {
		switch t.DataType {
		case model.TypeBool:
			t.Sim = &model.Simulation{Mode: model.SimToggle, Min: 0, Max: 1, PeriodS: 10}
		case model.TypeDBI:
			t.Sim = &model.Simulation{Mode: model.SimToggle, Min: 1, Max: 2, PeriodS: 10}
		default:
			if t.Role == model.RoleCounter {
				t.Sim = &model.Simulation{Mode: model.SimRandom, Min: 1, Max: 5, PeriodS: 1}
			} else {
				span := math.Max(10, math.Abs(t.Value)*0.1)
				t.Sim = &model.Simulation{Mode: model.SimRandom, Min: t.Value - span, Max: t.Value + span, PeriodS: 1}
			}
		}
		a.logLocked(true, "ui", fmt.Sprintf("Simulasi %s diaktifkan (%s)", t.Name, t.Sim.Mode))
	}
	a.persistLocked()
	return nil
}

func (a *App) CreateTag(input model.TagInput, autoFeedback bool) (model.Tag, error) {
	if err := input.NormalizeAndValidate(); err != nil {
		return model.Tag{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := model.CheckConflict(a.Config.Tags, input, 0); err != nil {
		return model.Tag{}, err
	}
	if autoFeedback && input.Feedback != nil {
		fbIdx := a.findTagByAddrLocked(input.UnitID, input.Feedback.Table, input.Feedback.Address, input.Feedback.BitOffset)
		if fbIdx < 0 {
			fbDT := model.TypeDBI
			fbVal := 2.0
			fbRole := model.RoleSignal
			if input.Role == model.RoleSetpoint {
				fbDT = input.DataType
				fbVal = input.Value
				fbRole = model.RoleTelemetry
			}
			fbInput := model.TagInput{
				UnitID:    input.UnitID,
				Role:      fbRole,
				Table:     input.Feedback.Table,
				Address:   input.Feedback.Address,
				BitOffset: input.Feedback.BitOffset,
				DataType:  fbDT,
				Name:      input.Name + " Status",
				Unit:      input.Unit,
				Value:     fbVal,
				Scale:     1,
			}
			if err := fbInput.NormalizeAndValidate(); err == nil {
				if err := model.CheckConflict(a.Config.Tags, fbInput, 0); err == nil {
					fbTag := model.Tag{ID: a.Config.NextID, TagInput: fbInput}
					a.Config.NextID++
					a.Config.Tags = append(a.Config.Tags, fbTag)
					a.ProjectTagLocked(fbTag)
				}
			}
		}
	}
	tag := model.Tag{ID: a.Config.NextID, TagInput: input}
	a.Config.NextID++
	a.Config.Tags = append(a.Config.Tags, tag)
	a.ProjectTagLocked(tag)
	a.logLocked(true, "ui", fmt.Sprintf("Tambah %s[u%d:%s:%d] %q", tag.Role, tag.UnitID, tag.Table, tag.Address, tag.Name))
	a.persistLocked()
	return tag, nil
}

func (a *App) UpdateTag(id uint64, input model.TagInput) error {
	if err := input.NormalizeAndValidate(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.findTagIndexLocked(id)
	if idx < 0 {
		return fmt.Errorf("tag tidak ditemukan")
	}
	if err := model.CheckConflict(a.Config.Tags, input, id); err != nil {
		return err
	}
	a.Config.Tags[idx] = model.Tag{ID: id, TagInput: input}
	a.RebuildMemoryLocked()
	a.logLocked(true, "ui", fmt.Sprintf("Ubah %s[u%d:%s:%d] %q", input.Role, input.UnitID, input.Table, input.Address, input.Name))
	a.persistLocked()
	return nil
}

func (a *App) DeleteTag(id uint64) (model.Tag, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.findTagIndexLocked(id)
	if idx < 0 {
		return model.Tag{}, fmt.Errorf("tag tidak ditemukan")
	}
	removed := a.Config.Tags[idx]
	a.Config.Tags = append(a.Config.Tags[:idx], a.Config.Tags[idx+1:]...)
	a.RebuildMemoryLocked()
	a.logLocked(true, "ui", fmt.Sprintf("Hapus %s[u%d:%s:%d] %q", removed.Role, removed.UnitID, removed.Table, removed.Address, removed.Name))
	a.persistLocked()
	return removed, nil
}

func (a *App) ClearLogs() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Logs = nil
	a.Frames = nil
	a.Stats = Stats{}
	a.touchLocked()
}

func (a *App) ApplySimBatch(updates map[uint64]float64) {
	if len(updates) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	changed := false
	for i := range a.Config.Tags {
		if nv, ok := updates[a.Config.Tags[i].ID]; ok {
			a.Config.Tags[i].Value = nv
			a.ProjectTagLocked(a.Config.Tags[i])
			changed = true
		}
	}
	if changed {
		a.touchLocked()
	}
}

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

func (a *App) bulkCoversLocked(unitID uint8, table model.Table, addr uint16) bool {
	if a.bulkCount <= 0 || unitID != a.bulkUnitID || table != a.bulkTable {
		return false
	}
	regCnt := uint32(model.RegisterCount(a.bulkDT))
	end := uint32(a.bulkAddrBase) + uint32(a.bulkCount)*regCnt
	return uint32(addr) >= uint32(a.bulkAddrBase) && uint32(addr) < end
}

func (a *App) ConfigureBulk(unitID uint8, table model.Table, addrBase uint16, dt model.DataType, count int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.bulkUnitID = unitID
	a.bulkTable = table
	a.bulkAddrBase = addrBase
	a.bulkDT = dt
	a.bulkCount = count
	if count <= 0 {
		a.RebuildMemoryLocked()
		return
	}
	u := a.unitLocked(unitID)
	dst := &u.InputRegs
	if table == model.TableHoldingRegister {
		dst = &u.HoldingRegs
	}
	regCnt := int(model.RegisterCount(dt))
	for i := 0; i < count; i++ {
		idx := int(addrBase) + i*regCnt
		if idx+regCnt > 65536 {
			break
		}
		if dt == model.TypeFloat32 {
			bits := math.Float32bits(float32(i) * 0.5)
			dst[idx] = uint16(bits >> 16)
			dst[idx+1] = uint16(bits)
		} else {
			dst[idx] = uint16(i)
		}
	}
	a.touchLocked()
}

func (a *App) MutateBulk(rng *rand.Rand) uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.bulkCount <= 0 {
		return 0
	}
	u := a.unitLocked(a.bulkUnitID)
	dst := &u.InputRegs
	if a.bulkTable == model.TableHoldingRegister {
		dst = &u.HoldingRegs
	}
	regCnt := int(model.RegisterCount(a.bulkDT))
	for i := 0; i < a.bulkCount; i++ {
		idx := int(a.bulkAddrBase) + i*regCnt
		if idx+regCnt > 65536 {
			break
		}
		if a.bulkDT == model.TypeFloat32 {
			val := float32(math.Round(rng.Float64()*10000) / 100.0)
			bits := math.Float32bits(val)
			dst[idx] = uint16(bits >> 16)
			dst[idx+1] = uint16(bits)
		} else {
			dst[idx] = uint16(rng.Intn(10000))
		}
	}
	return uint64(a.bulkCount)
}

func (a *App) BurstBulk(count int, rng *rand.Rand) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.bulkCount <= 0 {
		return 0, fmt.Errorf("bulk tag belum aktif")
	}
	u := a.unitLocked(a.bulkUnitID)
	dst := &u.InputRegs
	if a.bulkTable == model.TableHoldingRegister {
		dst = &u.HoldingRegs
	}
	regCnt := int(model.RegisterCount(a.bulkDT))
	for k := 0; k < count; k++ {
		i := k % a.bulkCount
		idx := int(a.bulkAddrBase) + i*regCnt
		if idx+regCnt > 65536 {
			continue
		}
		if a.bulkDT == model.TypeFloat32 {
			val := float32(math.Round(rng.Float64()*100000) / 100.0)
			bits := math.Float32bits(val)
			dst[idx] = uint16(bits >> 16)
			dst[idx+1] = uint16(bits)
		} else {
			dst[idx] = uint16(rng.Intn(65535))
		}
	}
	return count, nil
}
