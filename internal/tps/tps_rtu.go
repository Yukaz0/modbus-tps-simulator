package tps

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"math/rand"
	"net"
	"sync"
)

type virtualRTU struct {
	mu     sync.RWMutex
	regs   [65536]uint16
	tags   int
	connMu sync.Mutex
	conns  map[net.Conn]struct{}
	ln     net.Listener
	port   uint16
}

func newVirtualRTU(tags int) *virtualRTU {
	v := &virtualRTU{
		tags:  tags,
		conns: make(map[net.Conn]struct{}),
	}
	for i := 0; i < tags; i++ {
		bits := math.Float32bits(float32(i) * 0.5)
		v.regs[i*2] = uint16(bits >> 16)
		v.regs[i*2+1] = uint16(bits)
	}
	return v
}

func (v *virtualRTU) mutate(rng *rand.Rand) uint64 {
	v.mu.Lock()
	for i := 0; i < v.tags; i++ {
		val := float32(math.Round(rng.Float64()*10000) / 100.0)
		bits := math.Float32bits(val)
		v.regs[i*2] = uint16(bits >> 16)
		v.regs[i*2+1] = uint16(bits)
	}
	v.mu.Unlock()
	return uint64(v.tags)
}

func (v *virtualRTU) dropAllConns() {
	v.connMu.Lock()
	for c := range v.conns {
		_ = c.Close()
	}
	v.connMu.Unlock()
}

func (v *virtualRTU) close() {
	if v.ln != nil {
		_ = v.ln.Close()
	}
	v.dropAllConns()
}

func (v *virtualRTU) serve(ctx context.Context, counters *Counters) {
	for {
		conn, err := v.ln.Accept()
		if err != nil {
			return
		}
		v.connMu.Lock()
		v.conns[conn] = struct{}{}
		v.connMu.Unlock()
		counters.ConnectionsOpen.Add(1)

		go func(c net.Conn) {
			defer func() {
				v.connMu.Lock()
				delete(v.conns, c)
				v.connMu.Unlock()
				counters.ConnectionsOpen.Add(-1)
				_ = c.Close()
			}()
			v.serveConn(ctx, c, counters)
		}(conn)
	}
}

func (v *virtualRTU) serveConn(ctx context.Context, conn net.Conn, counters *Counters) {
	hdr := make([]byte, 7)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if _, err := io.ReadFull(conn, hdr); err != nil {
			return
		}
		txID := binary.BigEndian.Uint16(hdr[0:2])
		protoID := binary.BigEndian.Uint16(hdr[2:4])
		length := binary.BigEndian.Uint16(hdr[4:6])
		unitID := hdr[6]
		if protoID != 0 || length < 2 || length > 254 {
			return
		}
		pdu := make([]byte, int(length)-1)
		if _, err := io.ReadFull(conn, pdu); err != nil {
			return
		}

		respPDU := v.handlePDU(pdu, counters)
		resp := make([]byte, 7+len(respPDU))
		binary.BigEndian.PutUint16(resp[0:2], txID)
		binary.BigEndian.PutUint16(resp[2:4], 0)
		binary.BigEndian.PutUint16(resp[4:6], uint16(1+len(respPDU)))
		resp[6] = unitID
		copy(resp[7:], respPDU)
		if _, err := conn.Write(resp); err != nil {
			return
		}
	}
}

func (v *virtualRTU) handlePDU(pdu []byte, counters *Counters) []byte {
	fc := pdu[0]
	switch fc {
	case 0x03, 0x04:
		if len(pdu) != 5 {
			counters.ExceptionResponses.Add(1)
			return []byte{fc | 0x80, 0x03}
		}
		addr := binary.BigEndian.Uint16(pdu[1:3])
		qty := binary.BigEndian.Uint16(pdu[3:5])
		if qty < 1 || qty > 125 || uint32(addr)+uint32(qty) > 65536 {
			counters.ExceptionResponses.Add(1)
			return []byte{fc | 0x80, 0x03}
		}
		counters.PollRequests.Add(1)
		deliv := uint64(qty / 2)
		if deliv == 0 {
			deliv = 1
		}
		counters.DeliveredValues.Add(deliv)
		resp := make([]byte, 2+int(qty)*2)
		resp[0] = fc
		resp[1] = byte(qty * 2)
		v.mu.RLock()
		for i := uint16(0); i < qty; i++ {
			binary.BigEndian.PutUint16(resp[2+i*2:4+i*2], v.regs[int(addr)+int(i)])
		}
		v.mu.RUnlock()
		return resp

	case 0x01, 0x02:
		if len(pdu) != 5 {
			counters.ExceptionResponses.Add(1)
			return []byte{fc | 0x80, 0x03}
		}
		qty := binary.BigEndian.Uint16(pdu[3:5])
		if qty < 1 || qty > 2000 {
			counters.ExceptionResponses.Add(1)
			return []byte{fc | 0x80, 0x03}
		}
		counters.PollRequests.Add(1)
		counters.DeliveredValues.Add(uint64(qty))
		bc := (int(qty) + 7) / 8
		resp := make([]byte, 2+bc)
		resp[0] = fc
		resp[1] = byte(bc)
		return resp

	case 0x05, 0x06:
		if len(pdu) != 5 {
			counters.ExceptionResponses.Add(1)
			return []byte{fc | 0x80, 0x03}
		}
		counters.WriteRequests.Add(1)
		if fc == 0x06 {
			addr := binary.BigEndian.Uint16(pdu[1:3])
			val := binary.BigEndian.Uint16(pdu[3:5])
			v.mu.Lock()
			v.regs[addr] = val
			v.mu.Unlock()
		}
		out := make([]byte, 5)
		copy(out, pdu)
		return out

	case 0x10:
		if len(pdu) < 6 {
			counters.ExceptionResponses.Add(1)
			return []byte{fc | 0x80, 0x03}
		}
		addr := binary.BigEndian.Uint16(pdu[1:3])
		qty := binary.BigEndian.Uint16(pdu[3:5])
		bc := int(pdu[5])
		if qty < 1 || qty > 123 || uint32(addr)+uint32(qty) > 65536 || bc != int(qty)*2 || len(pdu) != 6+bc {
			counters.ExceptionResponses.Add(1)
			return []byte{fc | 0x80, 0x03}
		}
		counters.WriteRequests.Add(1)
		v.mu.Lock()
		for i := uint16(0); i < qty; i++ {
			v.regs[int(addr)+int(i)] = binary.BigEndian.Uint16(pdu[6+i*2 : 8+i*2])
		}
		v.mu.Unlock()
		resp := make([]byte, 5)
		resp[0] = fc
		binary.BigEndian.PutUint16(resp[1:3], addr)
		binary.BigEndian.PutUint16(resp[3:5], qty)
		return resp

	default:
		counters.ExceptionResponses.Add(1)
		return []byte{fc | 0x80, 0x01}
	}
}
