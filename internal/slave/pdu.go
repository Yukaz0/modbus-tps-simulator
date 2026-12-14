package slave

import (
	"encoding/binary"

	"modbus-simulator/internal/model"
	"modbus-simulator/internal/state"
)

func FCName(fc uint8) string {
	switch fc {
	case 0x01:
		return "Read Coils"
	case 0x02:
		return "Read Discrete Inputs"
	case 0x03:
		return "Read Holding Registers"
	case 0x04:
		return "Read Input Registers"
	case 0x05:
		return "Write Single Coil"
	case 0x06:
		return "Write Single Register"
	case 0x0F:
		return "Write Multiple Coils"
	case 0x10:
		return "Write Multiple Registers"
	case 0x16:
		return "Mask Write Register"
	default:
		return "Unsupported"
	}
}

func exceptionPDU(fc, exc uint8) []byte {
	return []byte{fc | 0x80, exc}
}

func packBits(bits []bool) []byte {
	byteCnt := (len(bits) + 7) / 8
	out := make([]byte, byteCnt)
	for i, b := range bits {
		if b {
			out[i/8] |= 1 << (uint(i) % 8)
		}
	}
	return out
}

func HandlePDU(app *state.App, unitID uint8, pdu []byte) ([]byte, uint16, uint16, bool, uint8) {
	if len(pdu) < 1 {
		return exceptionPDU(0x00, 0x01), 0, 0, false, 0x01
	}
	fc := pdu[0]
	switch fc {
	case 0x01, 0x02:
		if len(pdu) != 5 {
			return exceptionPDU(fc, 0x03), 0, 0, false, 0x03
		}
		addr := binary.BigEndian.Uint16(pdu[1:3])
		qty := binary.BigEndian.Uint16(pdu[3:5])
		if qty < 1 || qty > 2000 || uint32(addr)+uint32(qty) > 65536 {
			return exceptionPDU(fc, 0x03), addr, qty, false, 0x03
		}
		table := model.TableCoil
		if fc == 0x02 {
			table = model.TableDiscreteInput
		}
		exc, bits, _ := app.CheckRead(unitID, table, addr, qty)
		if exc != 0 {
			return exceptionPDU(fc, exc), addr, qty, false, exc
		}
		packed := packBits(bits)
		resp := make([]byte, 2+len(packed))
		resp[0] = fc
		resp[1] = byte(len(packed))
		copy(resp[2:], packed)
		return resp, addr, qty, false, 0

	case 0x03, 0x04:
		if len(pdu) != 5 {
			return exceptionPDU(fc, 0x03), 0, 0, false, 0x03
		}
		addr := binary.BigEndian.Uint16(pdu[1:3])
		qty := binary.BigEndian.Uint16(pdu[3:5])
		if qty < 1 || qty > 125 || uint32(addr)+uint32(qty) > 65536 {
			return exceptionPDU(fc, 0x03), addr, qty, false, 0x03
		}
		table := model.TableHoldingRegister
		if fc == 0x04 {
			table = model.TableInputRegister
		}
		exc, _, regs := app.CheckRead(unitID, table, addr, qty)
		if exc != 0 {
			return exceptionPDU(fc, exc), addr, qty, false, exc
		}
		resp := make([]byte, 2+len(regs)*2)
		resp[0] = fc
		resp[1] = byte(len(regs) * 2)
		for i, r := range regs {
			binary.BigEndian.PutUint16(resp[2+i*2:4+i*2], r)
		}
		return resp, addr, qty, false, 0

	case 0x05:
		if len(pdu) != 5 {
			return exceptionPDU(fc, 0x03), 0, 0, true, 0x03
		}
		addr := binary.BigEndian.Uint16(pdu[1:3])
		val := binary.BigEndian.Uint16(pdu[3:5])
		if val != 0x0000 && val != 0xFF00 {
			return exceptionPDU(fc, 0x03), addr, 1, true, 0x03
		}
		exc := app.HandleMasterWrite(unitID, model.TableCoil, addr, 1, func(u *state.UnitMemory) {
			u.Coils[addr] = val == 0xFF00
		})
		if exc != 0 {
			return exceptionPDU(fc, exc), addr, 1, true, exc
		}
		resp := make([]byte, 5)
		copy(resp, pdu)
		return resp, addr, 1, true, 0

	case 0x06:
		if len(pdu) != 5 {
			return exceptionPDU(fc, 0x03), 0, 0, true, 0x03
		}
		addr := binary.BigEndian.Uint16(pdu[1:3])
		val := binary.BigEndian.Uint16(pdu[3:5])
		exc := app.HandleMasterWrite(unitID, model.TableHoldingRegister, addr, 1, func(u *state.UnitMemory) {
			u.HoldingRegs[addr] = val
		})
		if exc != 0 {
			return exceptionPDU(fc, exc), addr, 1, true, exc
		}
		resp := make([]byte, 5)
		copy(resp, pdu)
		return resp, addr, 1, true, 0

	case 0x0F:
		if len(pdu) < 6 {
			return exceptionPDU(fc, 0x03), 0, 0, true, 0x03
		}
		addr := binary.BigEndian.Uint16(pdu[1:3])
		qty := binary.BigEndian.Uint16(pdu[3:5])
		byteCnt := int(pdu[5])
		expected := (int(qty) + 7) / 8
		if qty < 1 || qty > 1968 || uint32(addr)+uint32(qty) > 65536 || byteCnt != expected || len(pdu) != 6+byteCnt {
			return exceptionPDU(fc, 0x03), addr, qty, true, 0x03
		}
		data := pdu[6:]
		exc := app.HandleMasterWrite(unitID, model.TableCoil, addr, qty, func(u *state.UnitMemory) {
			for i := uint16(0); i < qty; i++ {
				u.Coils[int(addr)+int(i)] = (data[i/8] & (1 << (uint(i) % 8))) != 0
			}
		})
		if exc != 0 {
			return exceptionPDU(fc, exc), addr, qty, true, exc
		}
		resp := make([]byte, 5)
		resp[0] = fc
		binary.BigEndian.PutUint16(resp[1:3], addr)
		binary.BigEndian.PutUint16(resp[3:5], qty)
		return resp, addr, qty, true, 0

	case 0x10:
		if len(pdu) < 6 {
			return exceptionPDU(fc, 0x03), 0, 0, true, 0x03
		}
		addr := binary.BigEndian.Uint16(pdu[1:3])
		qty := binary.BigEndian.Uint16(pdu[3:5])
		byteCnt := int(pdu[5])
		if qty < 1 || qty > 123 || uint32(addr)+uint32(qty) > 65536 || byteCnt != int(qty)*2 || len(pdu) != 6+byteCnt {
			return exceptionPDU(fc, 0x03), addr, qty, true, 0x03
		}
		data := pdu[6:]
		exc := app.HandleMasterWrite(unitID, model.TableHoldingRegister, addr, qty, func(u *state.UnitMemory) {
			for i := uint16(0); i < qty; i++ {
				u.HoldingRegs[int(addr)+int(i)] = binary.BigEndian.Uint16(data[i*2 : i*2+2])
			}
		})
		if exc != 0 {
			return exceptionPDU(fc, exc), addr, qty, true, exc
		}
		resp := make([]byte, 5)
		resp[0] = fc
		binary.BigEndian.PutUint16(resp[1:3], addr)
		binary.BigEndian.PutUint16(resp[3:5], qty)
		return resp, addr, qty, true, 0

	case 0x16:
		if len(pdu) != 7 {
			return exceptionPDU(fc, 0x03), 0, 0, true, 0x03
		}
		addr := binary.BigEndian.Uint16(pdu[1:3])
		andMask := binary.BigEndian.Uint16(pdu[3:5])
		orMask := binary.BigEndian.Uint16(pdu[5:7])
		exc := app.HandleMasterWrite(unitID, model.TableHoldingRegister, addr, 1, func(u *state.UnitMemory) {
			cur := u.HoldingRegs[addr]
			u.HoldingRegs[addr] = (cur & andMask) | (orMask &^ andMask)
		})
		if exc != 0 {
			return exceptionPDU(fc, exc), addr, 1, true, exc
		}
		resp := make([]byte, 7)
		copy(resp, pdu)
		return resp, addr, 1, true, 0

	default:
		return exceptionPDU(fc, 0x01), 0, 0, false, 0x01
	}
}
