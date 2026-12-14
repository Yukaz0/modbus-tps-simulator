package model

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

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
