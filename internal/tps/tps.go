package tps

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"sync"
	"time"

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

type Engine struct {
	mu       sync.Mutex
	host     PrimaryHost
	counters *Counters
	sampler  *Sampler
	cfg      Config
	running  bool
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	rtus     []*virtualRTU
	ports    []uint16
}

func NewEngine(host PrimaryHost, counters *Counters) *Engine {
	return &Engine{
		host:     host,
		counters: counters,
		sampler:  NewSampler(),
		cfg:      DefaultConfig(),
	}
}

func (e *Engine) IsRunning() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.running
}

func (e *Engine) StartSampler(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.mu.Lock()
			running := e.running
			endpoints := 1 + len(e.ports)
			bulkTags := 0
			tagsPerRTU := 0
			if running {
				bulkTags = e.cfg.BulkTags
				tagsPerRTU = e.cfg.TagsPerRTU
			}
			extra := len(e.ports)
			e.mu.Unlock()

			totalPoints := e.host.TotalPoints() + bulkTags + extra*tagsPerRTU
			_, advanced := e.sampler.Sample(e.counters, time.Now().UnixMilli(), endpoints, totalPoints)
			if running || advanced || e.counters.ConnectionsOpen.Load() > 0 {
				e.host.Touch()
			}
		}
	}
}

func (e *Engine) Start(cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	e.Stop()

	ctx, cancel := context.WithCancel(context.Background())
	bindIP := e.host.BindIP()
	rtus := make([]*virtualRTU, 0, cfg.ExtraRTUs)
	ports := make([]uint16, 0, cfg.ExtraRTUs)

	for i := 0; i < cfg.ExtraRTUs; i++ {
		port := cfg.PortBase + uint16(i)
		addr := fmt.Sprintf("%s:%d", bindIP, port)
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			for _, r := range rtus {
				r.close()
			}
			cancel()
			return fmt.Errorf("gagal bind virtual RTU %s: %w", addr, err)
		}
		v := newVirtualRTU(cfg.TagsPerRTU)
		v.ln = ln
		v.port = port
		if ta, ok := ln.Addr().(*net.TCPAddr); ok {
			v.port = uint16(ta.Port)
		}
		rtus = append(rtus, v)
		ports = append(ports, v.port)
	}

	e.host.ConfigureBulk(1, cfg.BulkTable, cfg.AddrBase, cfg.BulkDataType, cfg.BulkTags)

	e.mu.Lock()
	e.cfg = cfg
	e.running = true
	e.cancel = cancel
	e.rtus = rtus
	e.ports = ports
	e.mu.Unlock()

	if cfg.BulkTags > 0 && cfg.ChangeRateHz > 0 {
		period := time.Duration(float64(time.Second) / cfg.ChangeRateHz)
		if period < 2*time.Millisecond {
			period = 2 * time.Millisecond
		}
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			rng := rand.New(rand.NewSource(time.Now().UnixNano()))
			ticker := time.NewTicker(period)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					n := e.host.MutateBulk(rng)
					e.counters.GeneratedValues.Add(n)
				}
			}
		}()
	}

	for _, v := range rtus {
		rtu := v
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			rtu.serve(ctx, e.counters)
		}()

		if cfg.TagsPerRTU > 0 && cfg.ChangeRateHz > 0 {
			period := time.Duration(float64(time.Second) / cfg.ChangeRateHz)
			if period < 5*time.Millisecond {
				period = 5 * time.Millisecond
			}
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				rng := rand.New(rand.NewSource(time.Now().UnixNano() + int64(rtu.port)))
				ticker := time.NewTicker(period)
				defer ticker.Stop()
				chaosProb := cfg.ChaosDropPct / 100.0
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						if chaosProb > 0 && rng.Float64() < chaosProb {
							rtu.dropAllConns()
							e.counters.ChaosDrops.Add(1)
						}
						n := rtu.mutate(rng)
						e.counters.GeneratedValues.Add(n)
					}
				}
			}()
		}
	}

	if cfg.LoopbackPollers > 0 {
		type pollTarget struct {
			port     uint16
			fc       uint8
			addrBase uint16
			regCount uint16
		}
		var targets []pollTarget
		primaryPort := e.host.PrimaryPort()
		if cfg.BulkTags > 0 && primaryPort > 0 {
			fc := uint8(0x04)
			if cfg.BulkTable == model.TableHoldingRegister {
				fc = 0x03
			}
			regs := uint16(cfg.BulkTags) * model.RegisterCount(cfg.BulkDataType)
			targets = append(targets, pollTarget{
				port:     primaryPort,
				fc:       fc,
				addrBase: cfg.AddrBase,
				regCount: regs,
			})
		}
		for _, p := range ports {
			targets = append(targets, pollTarget{
				port:     p,
				fc:       0x04,
				addrBase: 0,
				regCount: uint16(cfg.TagsPerRTU) * 2,
			})
		}
		if len(targets) == 0 && primaryPort > 0 {
			targets = append(targets, pollTarget{
				port:     primaryPort,
				fc:       0x04,
				addrBase: 0,
				regCount: 10,
			})
		}
		pollInterval := time.Duration(float64(time.Second) / math.Max(1, cfg.ChangeRateHz))
		if pollInterval < 20*time.Millisecond {
			pollInterval = 20 * time.Millisecond
		}
		for i := 0; i < cfg.LoopbackPollers && len(targets) > 0; i++ {
			tgt := targets[i%len(targets)]
			e.wg.Add(1)
			go func(idx int, pt pollTarget) {
				defer e.wg.Done()
				runLoopbackPoller(ctx, pt.port, pt.fc, pt.addrBase, pt.regCount, pollInterval)
			}(i, tgt)
		}
	}

	e.host.Log(true, "tps", fmt.Sprintf("Generator TPS aktif: %d bulk tag + %d virtual RTU @ %.1f Hz", cfg.BulkTags, cfg.ExtraRTUs, cfg.ChangeRateHz))
	e.host.Touch()
	return nil
}

func runLoopbackPoller(ctx context.Context, port uint16, fc uint8, addrBase, totalRegs uint16, interval time.Duration) {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	var conn net.Conn
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()

	var txID uint16
	hdr := make([]byte, 7)
	req := make([]byte, 12)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if conn == nil {
				c, err := net.DialTimeout("tcp", addr, time.Second)
				if err != nil {
					continue
				}
				conn = c
			}
			var off uint16
			for off < totalRegs {
				qty := totalRegs - off
				if qty > 50 {
					qty = 50
				}
				txID++
				binary.BigEndian.PutUint16(req[0:2], txID)
				binary.BigEndian.PutUint16(req[2:4], 0)
				binary.BigEndian.PutUint16(req[4:6], 6)
				req[6] = 1
				req[7] = fc
				binary.BigEndian.PutUint16(req[8:10], addrBase+off)
				binary.BigEndian.PutUint16(req[10:12], qty)

				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				if _, err := conn.Write(req); err != nil {
					_ = conn.Close()
					conn = nil
					break
				}
				if _, err := io.ReadFull(conn, hdr); err != nil {
					_ = conn.Close()
					conn = nil
					break
				}
				plen := int(binary.BigEndian.Uint16(hdr[4:6])) - 1
				if plen < 1 || plen > 256 {
					_ = conn.Close()
					conn = nil
					break
				}
				buf := make([]byte, plen)
				if _, err := io.ReadFull(conn, buf); err != nil {
					_ = conn.Close()
					conn = nil
					break
				}
				off += qty
			}
		}
	}
}

func (e *Engine) Stop() {
	e.mu.Lock()
	cancel := e.cancel
	rtus := e.rtus
	wasRunning := e.running
	e.running = false
	e.cancel = nil
	e.rtus = nil
	e.ports = nil
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, r := range rtus {
		r.close()
	}
	e.wg.Wait()
	e.host.ConfigureBulk(1, e.cfg.BulkTable, e.cfg.AddrBase, e.cfg.BulkDataType, 0)
	if wasRunning {
		e.host.Log(true, "tps", "Generator TPS dihentikan")
		e.host.Touch()
	}
}

func (e *Engine) Burst(count int) (int, error) {
	if count < 1 {
		count = 1
	}
	if count > 200000 {
		count = 200000
	}
	e.mu.Lock()
	rtus := append([]*virtualRTU(nil), e.rtus...)
	bulkTags := e.cfg.BulkTags
	e.mu.Unlock()

	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	if bulkTags > 0 {
		n, err := e.host.BurstBulk(count, rng)
		if err != nil {
			return 0, err
		}
		e.counters.GeneratedValues.Add(uint64(n))
		e.host.Log(true, "tps", fmt.Sprintf("Burst terkirim: %d mutasi nilai", n))
		e.host.Touch()
		return n, nil
	}
	if len(rtus) > 0 {
		for _, r := range rtus {
			r.mutate(rng)
		}
		e.counters.GeneratedValues.Add(uint64(count))
		e.host.Log(true, "tps", fmt.Sprintf("Burst virtual RTU: %d mutasi nilai", count))
		e.host.Touch()
		return count, nil
	}
	return 0, fmt.Errorf("aktifkan Generator TPS terlebih dahulu sebelum mengirim burst")
}

func (e *Engine) Snapshot() Status {
	latest, hist := e.sampler.Snapshot()
	e.mu.Lock()
	defer e.mu.Unlock()
	ports := make([]uint16, len(e.ports))
	copy(ports, e.ports)
	bulkActive := 0
	if e.running {
		bulkActive = e.cfg.BulkTags
	}
	return Status{
		Running:        e.running,
		Config:         e.cfg,
		BulkActive:     bulkActive,
		ActiveRTUPorts: ports,
		Metrics:        latest,
		History:        hist,
	}
}
