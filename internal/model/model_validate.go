package model

import (
	"fmt"
	"math"
	"strings"
)

func DefaultSettings() Settings {
	return Settings{
		BindIP:               "0.0.0.0",
		Port:                 5020,
		DefaultUnitID:        1,
		WordOrder:            OrderABCD,
		UnmappedPolicy:       "zero",
		LocalRejectException: 4,
		ResponseDelayMs:      0,
		DropEveryN:           0,
		Offline:              false,
	}
}

func (s *Settings) Validate() error {
	s.BindIP = strings.TrimSpace(s.BindIP)
	if s.BindIP == "" {
		return fmt.Errorf("IP bind wajib diisi")
	}
	if s.Port == 0 {
		return fmt.Errorf("port TCP harus lebih dari 0")
	}
	if s.DefaultUnitID < 1 || s.DefaultUnitID > 247 {
		return fmt.Errorf("unit ID default harus 1..247")
	}
	switch s.WordOrder {
	case OrderABCD, OrderCDAB, OrderBADC, OrderDCBA:
	case "":
		s.WordOrder = OrderABCD
	default:
		return fmt.Errorf("urutan word %q tidak didukung", s.WordOrder)
	}
	switch s.UnmappedPolicy {
	case "", "zero":
		s.UnmappedPolicy = "zero"
	case "exception_02":
	default:
		return fmt.Errorf("kebijakan alamat kosong harus zero atau exception_02")
	}
	if s.LocalRejectException == 0 {
		s.LocalRejectException = 4
	}
	if s.LocalRejectException != 4 && s.LocalRejectException != 6 {
		return fmt.Errorf("kode tolak Local harus 4 atau 6")
	}
	if s.ResponseDelayMs > 10000 {
		return fmt.Errorf("delay respons maksimal 10000 ms")
	}
	return nil
}

func (t *TagInput) EffectiveWordOrder(def WordOrder) WordOrder {
	if t.WordOrder != "" {
		return WordOrder(t.WordOrder)
	}
	if def != "" {
		return def
	}
	return OrderABCD
}

func (t *TagInput) EffectiveOpenValue() float64 {
	if t.OpenValue != nil {
		return *t.OpenValue
	}
	if t.Table == TableCoil {
		return 0
	}
	return 1
}

func (t *TagInput) EffectiveCloseValue() float64 {
	if t.CloseValue != nil {
		return *t.CloseValue
	}
	if t.Table == TableCoil {
		return 1
	}
	return 2
}

func IsBitTable(table Table) bool {
	return table == TableCoil || table == TableDiscreteInput
}

func IsWritableTable(table Table) bool {
	return table == TableCoil || table == TableHoldingRegister
}

func NormalizeValue(dt DataType, v float64) (float64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("nilai tidak valid")
	}
	switch dt {
	case TypeBool:
		if v != 0 {
			return 1, nil
		}
		return 0, nil
	case TypeDBI:
		if v < 0 || v > 3 || math.Floor(v) != v {
			return 0, fmt.Errorf("nilai DBI harus 0 (intermediate), 1 (open), 2 (close), atau 3 (bad)")
		}
		return v, nil
	case TypeUint16:
		if v < 0 {
			return 0, nil
		}
		return math.Floor(v), nil
	case TypeUint32, TypeUint64:
		if v < 0 {
			return 0, nil
		}
		return v, nil
	default:
		return v, nil
	}
}

func (t *TagInput) NormalizeAndValidate() error {
	t.Name = strings.TrimSpace(t.Name)
	t.Unit = strings.TrimSpace(t.Unit)
	if t.Name == "" {
		return fmt.Errorf("nama tag wajib diisi")
	}
	if t.UnitID == 0 {
		t.UnitID = 1
	}
	if t.UnitID > 247 {
		return fmt.Errorf("unit ID harus 1..247")
	}
	switch t.Role {
	case RoleBreaker, RoleSignal, RoleTelemetry, RoleCounter, RoleSetpoint:
	default:
		return fmt.Errorf("peran tag %q tidak valid", t.Role)
	}
	switch t.Table {
	case TableCoil, TableDiscreteInput, TableInputRegister, TableHoldingRegister:
	default:
		return fmt.Errorf("tabel Modbus %q tidak valid", t.Table)
	}
	if (t.Role == RoleBreaker || t.Role == RoleSetpoint) && !IsWritableTable(t.Table) {
		return fmt.Errorf("peran %s hanya boleh di coil atau holding_register", t.Role)
	}
	switch t.DataType {
	case TypeBool, TypeDBI, TypeUint16, TypeInt16, TypeUint32, TypeInt32, TypeFloat32, TypeUint64, TypeInt64, TypeFloat64:
	default:
		return fmt.Errorf("tipe data %q tidak valid", t.DataType)
	}
	if IsBitTable(t.Table) {
		if t.DataType != TypeBool && t.DataType != TypeDBI {
			return fmt.Errorf("tabel bit (%s) hanya mendukung bool atau dbi", t.Table)
		}
		t.BitOffset = nil
		if t.DataType == TypeDBI && t.Address == math.MaxUint16 {
			return fmt.Errorf("alamat DBI 2-bit tidak boleh 65535")
		}
	} else {
		regCnt := RegisterCount(t.DataType)
		if uint32(t.Address)+uint32(regCnt) > 65536 {
			return fmt.Errorf("rentang register melebihi batas 65535")
		}
		if t.BitOffset != nil {
			if t.DataType != TypeBool && t.DataType != TypeDBI {
				return fmt.Errorf("bit offset hanya untuk bool atau dbi di register")
			}
			maxOff := uint8(15)
			if t.DataType == TypeDBI {
				maxOff = 14
			}
			if *t.BitOffset > maxOff {
				return fmt.Errorf("bit offset maksimal %d untuk %s", maxOff, t.DataType)
			}
		}
	}
	if t.WordOrder != "" {
		switch WordOrder(t.WordOrder) {
		case OrderABCD, OrderCDAB, OrderBADC, OrderDCBA:
		default:
			return fmt.Errorf("urutan word %q tidak valid", t.WordOrder)
		}
	}
	if t.Scale == 0 {
		t.Scale = 1
	}
	switch t.Exception {
	case 0, 2, 3, 4, 6:
	default:
		return fmt.Errorf("kode exception harus 0, 2, 3, 4, atau 6")
	}
	nv, err := NormalizeValue(t.DataType, t.Value)
	if err != nil {
		return err
	}
	t.Value = nv
	if t.CloseAddress != nil {
		if t.Role != RoleBreaker {
			return fmt.Errorf("close_address hanya untuk peran breaker")
		}
		if *t.CloseAddress == t.Address {
			return fmt.Errorf("close_address harus berbeda dari alamat Open")
		}
	}
	if t.PulseMs == 0 && t.Role == RoleBreaker {
		t.PulseMs = 500
	}
	if t.Feedback != nil {
		switch t.Role {
		case RoleBreaker:
			if t.Feedback.Table != TableDiscreteInput && t.Feedback.Table != TableInputRegister && t.Feedback.Table != TableHoldingRegister && t.Feedback.Table != TableCoil {
				return fmt.Errorf("tabel feedback tidak valid")
			}
		case RoleSetpoint:
			if t.Feedback.Table != TableInputRegister && t.Feedback.Table != TableHoldingRegister {
				return fmt.Errorf("feedback setpoint harus input_register atau holding_register")
			}
		default:
			return fmt.Errorf("feedback hanya untuk breaker atau setpoint")
		}
	}
	if t.LR != nil {
		if t.Role != RoleBreaker && t.Role != RoleSetpoint {
			return fmt.Errorf("interlock L/R hanya untuk breaker atau setpoint")
		}
	}
	if t.Sim != nil {
		switch t.Sim.Mode {
		case SimRandom, SimSine, SimRamp, SimToggle:
		default:
			return fmt.Errorf("mode simulasi %q tidak valid", t.Sim.Mode)
		}
		if t.Sim.Max < t.Sim.Min {
			return fmt.Errorf("simulasi: max harus >= min")
		}
		if t.Sim.PeriodS <= 0 {
			return fmt.Errorf("simulasi: periode harus > 0")
		}
	}
	return nil
}

type slot struct {
	unitID uint8
	table  Table
	addr   uint16
	mask   uint16
}

func (t TagInput) claimedSlots() []slot {
	var out []slot
	if IsBitTable(t.Table) {
		out = append(out, slot{t.UnitID, t.Table, t.Address, 1})
		if t.DataType == TypeDBI {
			out = append(out, slot{t.UnitID, t.Table, t.Address + 1, 1})
		}
		if t.CloseAddress != nil {
			out = append(out, slot{t.UnitID, t.Table, *t.CloseAddress, 1})
		}
		return out
	}
	mask := uint16(0xFFFF)
	if t.BitOffset != nil {
		if t.DataType == TypeDBI {
			mask = uint16(0x03) << *t.BitOffset
		} else {
			mask = uint16(0x01) << *t.BitOffset
		}
	}
	cnt := RegisterCount(t.DataType)
	for i := uint16(0); i < cnt; i++ {
		out = append(out, slot{t.UnitID, t.Table, t.Address + i, mask})
	}
	if t.CloseAddress != nil {
		out = append(out, slot{t.UnitID, t.Table, *t.CloseAddress, 0xFFFF})
	}
	return out
}

func (t TagInput) Overlaps(unitID uint8, table Table, start, qty uint16) bool {
	if t.UnitID != unitID || t.Table != table || qty == 0 {
		return false
	}
	end := uint32(start) + uint32(qty)
	for _, s := range t.claimedSlots() {
		if uint32(s.addr) >= uint32(start) && uint32(s.addr) < end {
			return true
		}
	}
	return false
}

func CheckConflict(tags []Tag, candidate TagInput, exceptID uint64) error {
	mine := candidate.claimedSlots()
	for _, existing := range tags {
		if existing.ID == exceptID {
			continue
		}
		for _, es := range existing.claimedSlots() {
			for _, ms := range mine {
				if es.unitID == ms.unitID && es.table == ms.table && es.addr == ms.addr && (es.mask&ms.mask) != 0 {
					return fmt.Errorf("unit %d %s[%d] bentrok dengan %q", ms.unitID, ms.table, ms.addr, existing.Name)
				}
			}
		}
	}
	return nil
}
