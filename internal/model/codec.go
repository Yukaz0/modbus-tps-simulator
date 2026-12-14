package model

import (
	"fmt"
	"math"
)

type Table string

const (
	TableCoil            Table = "coil"
	TableDiscreteInput   Table = "discrete_input"
	TableInputRegister   Table = "input_register"
	TableHoldingRegister Table = "holding_register"
)

type DataType string

const (
	TypeBool    DataType = "bool"
	TypeDBI     DataType = "dbi"
	TypeUint16  DataType = "uint16"
	TypeInt16   DataType = "int16"
	TypeUint32  DataType = "uint32"
	TypeInt32   DataType = "int32"
	TypeFloat32 DataType = "float32"
	TypeUint64  DataType = "uint64"
	TypeInt64   DataType = "int64"
	TypeFloat64 DataType = "float64"
)

type WordOrder string

const (
	OrderABCD WordOrder = "ABCD"
	OrderCDAB WordOrder = "CDAB"
	OrderBADC WordOrder = "BADC"
	OrderDCBA WordOrder = "DCBA"
)

type Role string

const (
	RoleBreaker   Role = "breaker"
	RoleSignal    Role = "signal"
	RoleTelemetry Role = "telemetry"
	RoleCounter   Role = "counter"
	RoleSetpoint  Role = "setpoint"
)

func RegisterCount(dt DataType) uint16 {
	switch dt {
	case TypeUint32, TypeInt32, TypeFloat32:
		return 2
	case TypeUint64, TypeInt64, TypeFloat64:
		return 4
	default:
		return 1
	}
}

func swapBytes(w uint16) uint16 {
	return (w >> 8) | (w << 8)
}

func reorderWords(words []uint16, order WordOrder) []uint16 {
	n := len(words)
	out := make([]uint16, n)
	copy(out, words)
	switch order {
	case OrderCDAB:
		for i := 0; i < n/2; i++ {
			out[i], out[n-1-i] = out[n-1-i], out[i]
		}
	case OrderBADC:
		for i := range out {
			out[i] = swapBytes(out[i])
		}
	case OrderDCBA:
		for i := 0; i < n/2; i++ {
			out[i], out[n-1-i] = out[n-1-i], out[i]
		}
		for i := range out {
			out[i] = swapBytes(out[i])
		}
	}
	return out
}

func EncodeWords(val float64, dt DataType, order WordOrder, scale, offset float64) []uint16 {
	if scale == 0 {
		scale = 1
	}
	raw := (val - offset) / scale
	switch dt {
	case TypeBool:
		if val != 0 {
			return []uint16{1}
		}
		return []uint16{0}
	case TypeDBI:
		v := uint16(math.Round(val)) & 0x03
		return []uint16{v}
	case TypeUint16:
		r := math.Round(raw)
		if r < 0 {
			r = 0
		} else if r > math.MaxUint16 {
			r = math.MaxUint16
		}
		return reorderWords([]uint16{uint16(r)}, order)
	case TypeInt16:
		r := math.Round(raw)
		if r < math.MinInt16 {
			r = math.MinInt16
		} else if r > math.MaxInt16 {
			r = math.MaxInt16
		}
		return reorderWords([]uint16{uint16(int16(r))}, order)
	case TypeUint32:
		r := math.Round(raw)
		if r < 0 {
			r = 0
		} else if r > math.MaxUint32 {
			r = math.MaxUint32
		}
		u := uint32(r)
		return reorderWords([]uint16{uint16(u >> 16), uint16(u)}, order)
	case TypeInt32:
		r := math.Round(raw)
		if r < math.MinInt32 {
			r = math.MinInt32
		} else if r > math.MaxInt32 {
			r = math.MaxInt32
		}
		u := uint32(int32(r))
		return reorderWords([]uint16{uint16(u >> 16), uint16(u)}, order)
	case TypeFloat32:
		u := math.Float32bits(float32(raw))
		return reorderWords([]uint16{uint16(u >> 16), uint16(u)}, order)
	case TypeUint64:
		r := math.Round(raw)
		if r < 0 {
			r = 0
		}
		u := uint64(r)
		return reorderWords([]uint16{uint16(u >> 48), uint16(u >> 32), uint16(u >> 16), uint16(u)}, order)
	case TypeInt64:
		u := uint64(int64(math.Round(raw)))
		return reorderWords([]uint16{uint16(u >> 48), uint16(u >> 32), uint16(u >> 16), uint16(u)}, order)
	case TypeFloat64:
		u := math.Float64bits(raw)
		return reorderWords([]uint16{uint16(u >> 48), uint16(u >> 32), uint16(u >> 16), uint16(u)}, order)
	default:
		return []uint16{uint16(math.Round(raw))}
	}
}

func DecodeWords(words []uint16, dt DataType, order WordOrder, scale, offset float64) float64 {
	if scale == 0 {
		scale = 1
	}
	w := reorderWords(words, order)
	var raw float64
	switch dt {
	case TypeBool:
		if len(w) > 0 && w[0] != 0 {
			return 1
		}
		return 0
	case TypeDBI:
		if len(w) > 0 {
			return float64(w[0] & 0x03)
		}
		return 0
	case TypeUint16:
		if len(w) < 1 {
			return 0
		}
		raw = float64(w[0])
	case TypeInt16:
		if len(w) < 1 {
			return 0
		}
		raw = float64(int16(w[0]))
	case TypeUint32:
		if len(w) < 2 {
			return 0
		}
		u := (uint32(w[0]) << 16) | uint32(w[1])
		raw = float64(u)
	case TypeInt32:
		if len(w) < 2 {
			return 0
		}
		u := (uint32(w[0]) << 16) | uint32(w[1])
		raw = float64(int32(u))
	case TypeFloat32:
		if len(w) < 2 {
			return 0
		}
		u := (uint32(w[0]) << 16) | uint32(w[1])
		f := float64(math.Float32frombits(u))
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0
		}
		raw = f
	case TypeUint64:
		if len(w) < 4 {
			return 0
		}
		u := (uint64(w[0]) << 48) | (uint64(w[1]) << 32) | (uint64(w[2]) << 16) | uint64(w[3])
		raw = float64(u)
	case TypeInt64:
		if len(w) < 4 {
			return 0
		}
		u := (uint64(w[0]) << 48) | (uint64(w[1]) << 32) | (uint64(w[2]) << 16) | uint64(w[3])
		raw = float64(int64(u))
	case TypeFloat64:
		if len(w) < 4 {
			return 0
		}
		u := (uint64(w[0]) << 48) | (uint64(w[1]) << 32) | (uint64(w[2]) << 16) | uint64(w[3])
		f := math.Float64frombits(u)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0
		}
		raw = f
	default:
		if len(w) > 0 {
			raw = float64(w[0])
		}
	}
	out := raw*scale + offset
	if dt == TypeFloat32 || dt == TypeFloat64 || scale != 1 || offset != 0 {
		out = math.Round(out*10000) / 10000
	}
	return out
}

func ApplyRegisterBits(reg uint16, dt DataType, bitOffset uint8, val float64, invert bool) uint16 {
	if dt == TypeDBI {
		if bitOffset > 14 {
			bitOffset = 14
		}
		v := uint16(math.Round(val)) & 0x03
		mask := uint16(0x03) << bitOffset
		return (reg &^ mask) | (v << bitOffset)
	}
	if bitOffset > 15 {
		bitOffset = 15
	}
	on := val != 0
	if invert {
		on = !on
	}
	mask := uint16(1) << bitOffset
	if on {
		return reg | mask
	}
	return reg &^ mask
}

func ExtractRegisterBits(reg uint16, dt DataType, bitOffset uint8, invert bool) float64 {
	if dt == TypeDBI {
		if bitOffset > 14 {
			bitOffset = 14
		}
		return float64((reg >> bitOffset) & 0x03)
	}
	if bitOffset > 15 {
		bitOffset = 15
	}
	on := ((reg >> bitOffset) & 0x01) != 0
	if invert {
		on = !on
	}
	if on {
		return 1
	}
	return 0
}

func FormatRefAddress(table Table, addr uint16) string {
	var base int
	switch table {
	case TableCoil:
		base = 0
	case TableDiscreteInput:
		base = 10000
	case TableInputRegister:
		base = 30000
	case TableHoldingRegister:
		base = 40000
	}
	if addr >= 9999 {
		return fmt.Sprintf("%06d", base*10+int(addr)+1)
	}
	return fmt.Sprintf("%05d", base+int(addr)+1)
}
