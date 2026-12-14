package state

import (
	"fmt"
	"modbus-simulator/internal/model"
	"time"
)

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
