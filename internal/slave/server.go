package slave

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"modbus-simulator/internal/state"
)

func formatHex(b []byte) string {
	s := strings.ToUpper(hex.EncodeToString(b))
	if len(s) <= 2 {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); i += 2 {
		if i > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(s[i : i+2])
	}
	return out.String()
}

func Start(app *state.App) error {
	app.StopActiveListener()

	snap := app.Snapshot()
	addr := fmt.Sprintf("%s:%d", snap.Settings.BindIP, snap.Settings.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		msg := fmt.Sprintf("gagal bind Modbus TCP %s: %v", addr, err)
		app.SetRunning(false, msg, nil)
		app.Log(false, "tcp", msg)
		return err
	}

	var mu sync.Mutex
	conns := make(map[net.Conn]struct{})
	stopFn := func() {
		_ = ln.Close()
		mu.Lock()
		for c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
	}

	app.SetRunning(true, "", stopFn)
	app.Log(true, "tcp", fmt.Sprintf("Modbus TCP slave aktif di %s (unit default %d)", addr, snap.Settings.DefaultUnitID))

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns[conn] = struct{}{}
			mu.Unlock()
			go func(c net.Conn) {
				defer func() {
					mu.Lock()
					delete(conns, c)
					mu.Unlock()
					_ = c.Close()
				}()
				serveConn(app, c)
			}(conn)
		}
	}()

	return nil
}

func Restart(app *state.App) error {
	app.StopActiveListener()
	time.Sleep(150 * time.Millisecond)
	return Start(app)
}

func serveConn(app *state.App, conn net.Conn) {
	remote := conn.RemoteAddr().String()
	app.RegisterClient(remote)
	defer app.UnregisterClient(remote)

	header := make([]byte, 7)
	for {
		if _, err := io.ReadFull(conn, header); err != nil {
			return
		}
		txID := binary.BigEndian.Uint16(header[0:2])
		protoID := binary.BigEndian.Uint16(header[2:4])
		length := binary.BigEndian.Uint16(header[4:6])
		unitID := header[6]
		if protoID != 0 || length < 2 || length > 254 {
			return
		}
		pdu := make([]byte, int(length)-1)
		if _, err := io.ReadFull(conn, pdu); err != nil {
			return
		}

		started := time.Now()
		reqFrame := append(append([]byte(nil), header...), pdu...)
		delayMs, drop, offline := app.NextRequestControl()

		if offline {
			app.RecordFrame(remote, unitID, pdu[0], FCName(pdu[0]), 0, 0, txID, formatHex(reqFrame), "", 0, time.Since(started).Microseconds(), false, true)
			continue
		}
		if delayMs > 0 {
			time.Sleep(time.Duration(delayMs) * time.Millisecond)
		}

		respPDU, addr, qty, isWrite, exc := HandlePDU(app, unitID, pdu)
		if drop {
			app.RecordFrame(remote, unitID, pdu[0], FCName(pdu[0]), addr, qty, txID, formatHex(reqFrame), "", exc, time.Since(started).Microseconds(), isWrite, true)
			continue
		}

		respFrame := make([]byte, 7+len(respPDU))
		binary.BigEndian.PutUint16(respFrame[0:2], txID)
		binary.BigEndian.PutUint16(respFrame[2:4], 0)
		binary.BigEndian.PutUint16(respFrame[4:6], uint16(1+len(respPDU)))
		respFrame[6] = unitID
		copy(respFrame[7:], respPDU)

		if _, err := conn.Write(respFrame); err != nil {
			return
		}
		app.RecordFrame(remote, unitID, pdu[0], FCName(pdu[0]), addr, qty, txID, formatHex(reqFrame), formatHex(respFrame), exc, time.Since(started).Microseconds(), isWrite, false)
	}
}
