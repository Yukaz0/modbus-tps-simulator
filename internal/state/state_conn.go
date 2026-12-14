package state

import (
	"fmt"
)

func (a *App) SetRunning(running bool, listenErr string, stopFn func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Running = running
	a.ListenError = listenErr
	a.StopListener = stopFn
	a.touchLocked()
}

func (a *App) StopActiveListener() {
	a.mu.Lock()
	fn := a.StopListener
	a.StopListener = nil
	a.Running = false
	a.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (a *App) RegisterClient(remote string) {
	a.Counters.ConnectionsOpen.Add(1)
	a.mu.Lock()
	defer a.mu.Unlock()
	now := NowMs()
	a.Clients[remote] = &ClientInfo{
		Remote:      remote,
		ConnectedMs: now,
		LastSeenMs:  now,
	}
	a.logLocked(true, "tcp", fmt.Sprintf("Master terhubung dari %s", remote))
}

func (a *App) UnregisterClient(remote string) {
	a.Counters.ConnectionsOpen.Add(-1)
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.Clients, remote)
	a.logLocked(true, "tcp", fmt.Sprintf("Master terputus dari %s", remote))
}

func (a *App) NextRequestControl() (delayMs uint32, drop bool, offline bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reqSeq++
	s := a.Config.Settings
	if s.Offline {
		return 0, true, true
	}
	if s.DropEveryN > 0 && (a.reqSeq%s.DropEveryN) == 0 {
		return s.ResponseDelayMs, true, false
	}
	return s.ResponseDelayMs, false, false
}

func (a *App) RecordFrame(remote string, unitID uint8, fc uint8, fcName string, addr, qty, txID uint16, reqHex, respHex string, exc uint8, durUs int64, write bool, dropped bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := NowMs()
	if c, ok := a.Clients[remote]; ok {
		c.LastSeenMs = now
		c.Requests++
	}
	a.Stats.RxFrames++
	if dropped {
		a.Stats.Dropped++
	} else {
		a.Stats.TxFrames++
	}
	if exc != 0 {
		a.Stats.Exceptions++
	}
	if now-a.frameWindowTs >= 1000 {
		a.frameWindowTs = now
		a.frameWindowCnt = 0
	}
	a.frameWindowCnt++
	if a.TPS != nil && a.TPS.IsRunning() && a.frameWindowCnt > 25 && exc == 0 && !write {
		return
	}
	a.NextFrameID++
	entry := FrameEntry{
		ID:         a.NextFrameID,
		TimeMs:     now,
		Remote:     remote,
		UnitID:     unitID,
		FC:         fc,
		FCName:     fcName,
		Address:    addr,
		Quantity:   qty,
		TxID:       txID,
		ReqHex:     reqHex,
		RespHex:    respHex,
		Exception:  exc,
		DurationUs: durUs,
		Write:      write,
	}
	a.Frames = append([]FrameEntry{entry}, a.Frames...)
	if len(a.Frames) > maxFrames {
		a.Frames = a.Frames[:maxFrames]
	}
	a.touchLocked()
}
