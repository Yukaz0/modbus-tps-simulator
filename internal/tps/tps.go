package tps

import (
	"fmt"
	"math"
	"math/rand"
	"modbus-simulator/internal/model"
)

type PrimaryHost interface {
	BindIP() string
	PrimaryPort() uint16
	TotalPoints() int
	ConfigureBulk(unitID uint8, table model.Table, addrBase uint16, dt model.DataType, count int)
	MutateBulk(rng *rand.Rand) uint64
	BurstBulk(count int, rng *rand.Rand) (int, error)
	Log(ok bool, source, text string)
	Touch()
}

type Config struct {
	BulkTags        int            `json:"bulk_tags"`
	AddrBase        uint16         `json:"addr_base"`
	BulkTable       model.Table    `json:"bulk_table"`
	BulkDataType    model.DataType `json:"bulk_data_type"`
	ExtraRTUs       int            `json:"extra_rtus"`
	PortBase        uint16         `json:"port_base"`
	TagsPerRTU      int            `json:"tags_per_rtu"`
	ChangeRateHz    float64        `json:"change_rate_hz"`
	ChaosDropPct    float64        `json:"chaos_drop_pct"`
	LoopbackPollers int            `json:"loopback_pollers"`
}

func DefaultConfig() Config {
	return Config{
		BulkTags:        200,
		AddrBase:        1000,
		BulkTable:       model.TableInputRegister,
		BulkDataType:    model.TypeFloat32,
		ExtraRTUs:       0,
		PortBase:        15020,
		TagsPerRTU:      50,
		ChangeRateHz:    10,
		ChaosDropPct:    0,
		LoopbackPollers: 0,
	}
}

func (c *Config) Validate() error {
	if c.BulkTable == "" {
		c.BulkTable = model.TableInputRegister
	}
	if c.BulkTable != model.TableInputRegister && c.BulkTable != model.TableHoldingRegister {
		return fmt.Errorf("tabel bulk harus input_register atau holding_register")
	}
	if c.BulkDataType == "" {
		c.BulkDataType = model.TypeFloat32
	}
	if c.BulkDataType != model.TypeFloat32 && c.BulkDataType != model.TypeUint16 {
		return fmt.Errorf("tipe data bulk harus float32 atau uint16")
	}
	if c.BulkTags < 0 || c.BulkTags > 20000 {
		return fmt.Errorf("maksimal 20.000 bulk tag pada server utama")
	}
	regCnt := uint32(model.RegisterCount(c.BulkDataType))
	if uint32(c.AddrBase)+uint32(c.BulkTags)*regCnt > 65536 {
		return fmt.Errorf("rentang alamat bulk melebihi batas register 65535")
	}
	if c.ExtraRTUs < 0 || c.ExtraRTUs > 500 {
		return fmt.Errorf("maksimal 500 virtual RTU tambahan")
	}
	if c.ExtraRTUs > 0 {
		if c.PortBase == 0 {
			return fmt.Errorf("port awal virtual RTU harus > 0")
		}
		if c.TagsPerRTU < 1 || c.TagsPerRTU > 500 {
			return fmt.Errorf("tag per virtual RTU harus 1..500")
		}
		if uint32(c.TagsPerRTU)*2 > 65536 {
			return fmt.Errorf("register per virtual RTU melebihi batas")
		}
	}
	if math.IsNaN(c.ChangeRateHz) || math.IsInf(c.ChangeRateHz, 0) || c.ChangeRateHz < 0 || c.ChangeRateHz > 200 {
		return fmt.Errorf("frekuensi perubahan harus antara 0..200 Hz")
	}
	if math.IsNaN(c.ChaosDropPct) || math.IsInf(c.ChaosDropPct, 0) || c.ChaosDropPct < 0 || c.ChaosDropPct > 100 {
		return fmt.Errorf("persentase chaos drop harus 0..100")
	}
	if c.LoopbackPollers < 0 || c.LoopbackPollers > 32 {
		return fmt.Errorf("jumlah loopback poller harus 0..32")
	}
	return nil
}

type Status struct {
	Running        bool     `json:"running"`
	Config         Config   `json:"config"`
	BulkActive     int      `json:"bulk_active"`
	ActiveRTUPorts []uint16 `json:"active_rtu_ports"`
	Metrics        Sample   `json:"metrics"`
	History        []Sample `json:"history"`
}
