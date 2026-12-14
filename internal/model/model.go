package model

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type SimMode string

const (
	SimRandom SimMode = "random"
	SimSine   SimMode = "sine"
	SimRamp   SimMode = "ramp"
	SimToggle SimMode = "toggle"
)

type Simulation struct {
	Mode    SimMode `json:"mode"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	PeriodS float64 `json:"period_s"`
}

type TagRef struct {
	Table     Table  `json:"table"`
	Address   uint16 `json:"address"`
	BitOffset *uint8 `json:"bit_offset,omitempty"`
}

type Feedback struct {
	Table     Table  `json:"table"`
	Address   uint16 `json:"address"`
	BitOffset *uint8 `json:"bit_offset,omitempty"`
	TravelMs  uint64 `json:"travel_ms"`
}

type TagInput struct {
	UnitID       uint8       `json:"unit_id"`
	Role         Role        `json:"role"`
	Table        Table       `json:"table"`
	Address      uint16      `json:"address"`
	BitOffset    *uint8      `json:"bit_offset,omitempty"`
	DataType     DataType    `json:"data_type"`
	WordOrder    string      `json:"word_order,omitempty"`
	Name         string      `json:"name"`
	Unit         string      `json:"unit,omitempty"`
	Value        float64     `json:"value"`
	Scale        float64     `json:"scale,omitempty"`
	Offset       float64     `json:"offset,omitempty"`
	Invert       bool        `json:"invert,omitempty"`
	Exception    uint8       `json:"exception,omitempty"`
	Sim          *Simulation `json:"sim,omitempty"`
	Feedback     *Feedback   `json:"feedback,omitempty"`
	LR           *TagRef     `json:"lr,omitempty"`
	Local        bool        `json:"local,omitempty"`
	CloseAddress *uint16     `json:"close_address,omitempty"`
	OpenValue    *float64    `json:"open_value,omitempty"`
	CloseValue   *float64    `json:"close_value,omitempty"`
	PulseMs      uint64      `json:"pulse_ms,omitempty"`
}

type Tag struct {
	ID uint64 `json:"id"`
	TagInput
}

type Settings struct {
	BindIP               string    `json:"bind_ip"`
	Port                 uint16    `json:"port"`
	DefaultUnitID        uint8     `json:"default_unit_id"`
	WordOrder            WordOrder `json:"word_order"`
	UnmappedPolicy       string    `json:"unmapped_policy"`
	LocalRejectException uint8     `json:"local_reject_exception"`
	ResponseDelayMs      uint32    `json:"response_delay_ms"`
	DropEveryN           uint32    `json:"drop_every_n"`
	Offline              bool      `json:"offline"`
}

type Config struct {
	Settings Settings `json:"settings"`
	Tags     []Tag    `json:"tags"`
	NextID   uint64   `json:"next_id"`
}

type Export struct {
	Settings Settings   `json:"settings"`
	Tags     []TagInput `json:"tags"`
}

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

func LoadOrSample(path string) (Config, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return SampleConfig(), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := cfg.Settings.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func SeedFromFile(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var exp Export
	if err := json.Unmarshal(b, &exp); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return ImportConfig(exp)
}

func (c *Config) SaveAtomic(path string) error {
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if dir != "." && dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (c *Config) ExportConfig() Export {
	tags := make([]TagInput, 0, len(c.Tags))
	for _, t := range c.Tags {
		tags = append(tags, t.TagInput)
	}
	return Export{Settings: c.Settings, Tags: tags}
}

func ImportConfig(exp Export) (Config, error) {
	if err := exp.Settings.Validate(); err != nil {
		return Config{}, err
	}
	tags := make([]Tag, 0, len(exp.Tags))
	for i, input := range exp.Tags {
		if err := input.NormalizeAndValidate(); err != nil {
			return Config{}, fmt.Errorf("tag #%d (%s): %w", i+1, input.Name, err)
		}
		if err := CheckConflict(tags, input, 0); err != nil {
			return Config{}, fmt.Errorf("tag #%d (%s): %w", i+1, input.Name, err)
		}
		tags = append(tags, Tag{ID: uint64(i + 1), TagInput: input})
	}
	return Config{
		Settings: exp.Settings,
		Tags:     tags,
		NextID:   uint64(len(tags) + 1),
	}, nil
}

func u8ptr(v uint8) *uint8      { return &v }
func u16ptr(v uint16) *uint16   { return &v }
func f64ptr(v float64) *float64 { return &v }

func SampleConfig() Config {
	inputs := []TagInput{
		{
			UnitID:   1,
			Role:     RoleSignal,
			Table:    TableDiscreteInput,
			Address:  0,
			DataType: TypeDBI,
			Name:     "CB Incoming 20 kV",
			Value:    2,
			Scale:    1,
		},
		{
			UnitID:   1,
			Role:     RoleBreaker,
			Table:    TableCoil,
			Address:  0,
			DataType: TypeBool,
			Name:     "CB Incoming 20 kV",
			Value:    1,
			Scale:    1,
			PulseMs:  500,
			Feedback: &Feedback{Table: TableDiscreteInput, Address: 0, TravelMs: 2000},
			LR:       &TagRef{Table: TableDiscreteInput, Address: 10},
		},
		{
			UnitID:   1,
			Role:     RoleSignal,
			Table:    TableDiscreteInput,
			Address:  2,
			DataType: TypeDBI,
			Name:     "LBS Feeder 1",
			Value:    1,
			Scale:    1,
		},
		{
			UnitID:       1,
			Role:         RoleBreaker,
			Table:        TableCoil,
			Address:      1,
			CloseAddress: u16ptr(2),
			DataType:     TypeBool,
			Name:         "LBS Feeder 1",
			Value:        0,
			Scale:        1,
			PulseMs:      500,
			Feedback:     &Feedback{Table: TableDiscreteInput, Address: 2, TravelMs: 2500},
		},
		{
			UnitID:    1,
			Role:      RoleSignal,
			Table:     TableInputRegister,
			Address:   0,
			BitOffset: u8ptr(0),
			DataType:  TypeDBI,
			Name:      "LBS Feeder 2 (Bit 0..1)",
			Value:     2,
			Scale:     1,
		},
		{
			UnitID:     1,
			Role:       RoleBreaker,
			Table:      TableHoldingRegister,
			Address:    0,
			DataType:   TypeUint16,
			Name:       "LBS Feeder 2",
			Value:      2,
			Scale:      1,
			OpenValue:  f64ptr(1),
			CloseValue: f64ptr(2),
			Feedback:   &Feedback{Table: TableInputRegister, Address: 0, BitOffset: u8ptr(0), TravelMs: 1500},
		},
		{
			UnitID:   1,
			Role:     RoleSignal,
			Table:    TableDiscreteInput,
			Address:  8,
			DataType: TypeBool,
			Name:     "Relay OCR Trip",
			Value:    0,
			Scale:    1,
		},
		{
			UnitID:   1,
			Role:     RoleSignal,
			Table:    TableDiscreteInput,
			Address:  9,
			DataType: TypeBool,
			Name:     "Relay GFR Trip",
			Value:    0,
			Scale:    1,
		},
		{
			UnitID:   1,
			Role:     RoleSignal,
			Table:    TableDiscreteInput,
			Address:  10,
			DataType: TypeBool,
			Name:     "CB Incoming L/R",
			Value:    1,
			Scale:    1,
		},
		{
			UnitID:   1,
			Role:     RoleTelemetry,
			Table:    TableInputRegister,
			Address:  2,
			DataType: TypeFloat32,
			Name:     "Tegangan Bus 20 kV",
			Unit:     "kV",
			Value:    20.1,
			Scale:    1,
			Sim:      &Simulation{Mode: SimSine, Min: 19.6, Max: 20.4, PeriodS: 45},
		},
		{
			UnitID:   1,
			Role:     RoleTelemetry,
			Table:    TableInputRegister,
			Address:  4,
			DataType: TypeFloat32,
			Name:     "Arus Phase R",
			Unit:     "A",
			Value:    112.5,
			Scale:    1,
			Sim:      &Simulation{Mode: SimRandom, Min: 85, Max: 145, PeriodS: 1},
		},
		{
			UnitID:   1,
			Role:     RoleTelemetry,
			Table:    TableInputRegister,
			Address:  6,
			DataType: TypeInt16,
			Name:     "Frekuensi Sistem",
			Unit:     "Hz",
			Value:    50.0,
			Scale:    0.01,
			Sim:      &Simulation{Mode: SimRandom, Min: 49.85, Max: 50.15, PeriodS: 1},
		},
		{
			UnitID:   1,
			Role:     RoleTelemetry,
			Table:    TableInputRegister,
			Address:  8,
			DataType: TypeFloat32,
			Name:     "Feedback Setpoint Daya",
			Unit:     "MW",
			Value:    1.5,
			Scale:    1,
		},
		{
			UnitID:   1,
			Role:     RoleCounter,
			Table:    TableHoldingRegister,
			Address:  10,
			DataType: TypeUint32,
			Name:     "Energi Export",
			Unit:     "kWh",
			Value:    12400,
			Scale:    1,
			Sim:      &Simulation{Mode: SimRandom, Min: 1, Max: 4, PeriodS: 1},
		},
		{
			UnitID:   1,
			Role:     RoleSetpoint,
			Table:    TableHoldingRegister,
			Address:  12,
			DataType: TypeFloat32,
			Name:     "Setpoint Daya Aktif",
			Unit:     "MW",
			Value:    1.5,
			Scale:    1,
			Feedback: &Feedback{Table: TableInputRegister, Address: 8, TravelMs: 400},
		},
		{
			UnitID:   2,
			Role:     RoleTelemetry,
			Table:    TableInputRegister,
			Address:  0,
			DataType: TypeFloat32,
			Name:     "Trafo Aux Tegangan",
			Unit:     "V",
			Value:    380.2,
			Scale:    1,
			Sim:      &Simulation{Mode: SimSine, Min: 376, Max: 384, PeriodS: 30},
		},
		{
			UnitID:   2,
			Role:     RoleTelemetry,
			Table:    TableInputRegister,
			Address:  2,
			DataType: TypeUint16,
			Name:     "Trafo Aux Beban",
			Unit:     "%",
			Value:    42,
			Scale:    1,
			Sim:      &Simulation{Mode: SimRandom, Min: 35, Max: 55, PeriodS: 1},
		},
	}
	tags := make([]Tag, 0, len(inputs))
	for i, in := range inputs {
		_ = in.NormalizeAndValidate()
		tags = append(tags, Tag{ID: uint64(i + 1), TagInput: in})
	}
	return Config{
		Settings: DefaultSettings(),
		Tags:     tags,
		NextID:   uint64(len(tags) + 1),
	}
}
