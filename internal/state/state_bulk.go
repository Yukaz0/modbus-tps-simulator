package state

import (
	"fmt"
	"math"
	"math/rand"
	"modbus-simulator/internal/model"
)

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
