package sim

import (
	"context"
	"math"
	"math/rand"
	"time"

	"modbus-simulator/internal/model"
	"modbus-simulator/internal/state"
)

func Run(ctx context.Context, app *state.App) {
	started := time.Now()
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t := time.Since(started).Seconds()
			snap := app.Snapshot()
			updates := make(map[uint64]float64)
			for _, tv := range snap.Tags {
				if tv.Sim == nil {
					continue
				}
				nv, ok := nextValue(tv.Tag, t, rng)
				if ok && nv != tv.Value {
					updates[tv.ID] = nv
				}
			}
			app.ApplySimBatch(updates)
		}
	}
}

func nextValue(tag model.Tag, t float64, rng *rand.Rand) (float64, bool) {
	sim := tag.Sim
	span := sim.Max - sim.Min
	phase := t / sim.PeriodS
	secondHalf := uint64(phase)%2 == 1

	var raw float64
	if tag.Role == model.RoleCounter {
		raw = tag.Value + math.Round(sim.Min+rng.Float64()*span)
	} else {
		switch sim.Mode {
		case model.SimToggle:
			if tag.DataType == model.TypeDBI {
				if secondHalf {
					raw = 2
				} else {
					raw = 1
				}
			} else if secondHalf {
				raw = sim.Max
			} else {
				raw = sim.Min
			}
		case model.SimRandom:
			delta := (rng.Float64()*2 - 1) * span * 0.05
			raw = math.Max(sim.Min, math.Min(sim.Max, tag.Value+delta))
		case model.SimSine:
			raw = sim.Min + span*(0.5+0.5*math.Sin(2*math.Pi*phase))
		case model.SimRamp:
			_, frac := math.Modf(phase)
			raw = sim.Min + span*frac
		default:
			return 0, false
		}
	}
	rounded := math.Round(raw*1000) / 1000
	nv, err := model.NormalizeValue(tag.DataType, rounded)
	if err != nil {
		return 0, false
	}
	return nv, true
}
