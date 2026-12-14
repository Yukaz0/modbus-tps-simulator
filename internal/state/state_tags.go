package state

import (
	"fmt"
	"math"
	"modbus-simulator/internal/model"
)

func (a *App) SetTagValue(id uint64, val float64, source string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.findTagIndexLocked(id)
	if idx < 0 {
		return fmt.Errorf("tag tidak ditemukan")
	}
	nv, err := model.NormalizeValue(a.Config.Tags[idx].DataType, val)
	if err != nil {
		return err
	}
	a.Config.Tags[idx].Value = nv
	a.ProjectTagLocked(a.Config.Tags[idx])
	t := a.Config.Tags[idx]
	a.logLocked(true, source, fmt.Sprintf("%s[u%d:%d] = %g %s", t.Name, t.UnitID, t.Address, nv, t.Unit))
	a.persistLocked()
	return nil
}

func (a *App) SetTagException(id uint64, exc uint8) error {
	switch exc {
	case 0, 2, 3, 4, 6:
	default:
		return fmt.Errorf("kode exception harus 0, 2, 3, 4, atau 6")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.findTagIndexLocked(id)
	if idx < 0 {
		return fmt.Errorf("tag tidak ditemukan")
	}
	a.Config.Tags[idx].Exception = exc
	t := a.Config.Tags[idx]
	if exc == 0 {
		a.logLocked(true, "ui", fmt.Sprintf("Fault %s[u%d:%d] dinormalkan", t.Name, t.UnitID, t.Address))
	} else {
		a.logLocked(false, "ui", fmt.Sprintf("Fault %s[u%d:%d] aktif: Ex 0x%02X", t.Name, t.UnitID, t.Address, exc))
	}
	a.persistLocked()
	return nil
}

func (a *App) ToggleTagSim(id uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.findTagIndexLocked(id)
	if idx < 0 {
		return fmt.Errorf("tag tidak ditemukan")
	}
	t := &a.Config.Tags[idx]
	if t.Sim != nil {
		t.Sim = nil
		a.logLocked(true, "ui", fmt.Sprintf("Simulasi %s dimatikan", t.Name))
	} else {
		switch t.DataType {
		case model.TypeBool:
			t.Sim = &model.Simulation{Mode: model.SimToggle, Min: 0, Max: 1, PeriodS: 10}
		case model.TypeDBI:
			t.Sim = &model.Simulation{Mode: model.SimToggle, Min: 1, Max: 2, PeriodS: 10}
		default:
			if t.Role == model.RoleCounter {
				t.Sim = &model.Simulation{Mode: model.SimRandom, Min: 1, Max: 5, PeriodS: 1}
			} else {
				span := math.Max(10, math.Abs(t.Value)*0.1)
				t.Sim = &model.Simulation{Mode: model.SimRandom, Min: t.Value - span, Max: t.Value + span, PeriodS: 1}
			}
		}
		a.logLocked(true, "ui", fmt.Sprintf("Simulasi %s diaktifkan (%s)", t.Name, t.Sim.Mode))
	}
	a.persistLocked()
	return nil
}

func (a *App) CreateTag(input model.TagInput, autoFeedback bool) (model.Tag, error) {
	if err := input.NormalizeAndValidate(); err != nil {
		return model.Tag{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := model.CheckConflict(a.Config.Tags, input, 0); err != nil {
		return model.Tag{}, err
	}
	if autoFeedback && input.Feedback != nil {
		fbIdx := a.findTagByAddrLocked(input.UnitID, input.Feedback.Table, input.Feedback.Address, input.Feedback.BitOffset)
		if fbIdx < 0 {
			fbDT := model.TypeDBI
			fbVal := 2.0
			fbRole := model.RoleSignal
			if input.Role == model.RoleSetpoint {
				fbDT = input.DataType
				fbVal = input.Value
				fbRole = model.RoleTelemetry
			}
			fbInput := model.TagInput{
				UnitID:    input.UnitID,
				Role:      fbRole,
				Table:     input.Feedback.Table,
				Address:   input.Feedback.Address,
				BitOffset: input.Feedback.BitOffset,
				DataType:  fbDT,
				Name:      input.Name + " Status",
				Unit:      input.Unit,
				Value:     fbVal,
				Scale:     1,
			}
			if err := fbInput.NormalizeAndValidate(); err == nil {
				if err := model.CheckConflict(a.Config.Tags, fbInput, 0); err == nil {
					fbTag := model.Tag{ID: a.Config.NextID, TagInput: fbInput}
					a.Config.NextID++
					a.Config.Tags = append(a.Config.Tags, fbTag)
					a.ProjectTagLocked(fbTag)
				}
			}
		}
	}
	tag := model.Tag{ID: a.Config.NextID, TagInput: input}
	a.Config.NextID++
	a.Config.Tags = append(a.Config.Tags, tag)
	a.ProjectTagLocked(tag)
	a.logLocked(true, "ui", fmt.Sprintf("Tambah %s[u%d:%s:%d] %q", tag.Role, tag.UnitID, tag.Table, tag.Address, tag.Name))
	a.persistLocked()
	return tag, nil
}

func (a *App) UpdateTag(id uint64, input model.TagInput) error {
	if err := input.NormalizeAndValidate(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.findTagIndexLocked(id)
	if idx < 0 {
		return fmt.Errorf("tag tidak ditemukan")
	}
	if err := model.CheckConflict(a.Config.Tags, input, id); err != nil {
		return err
	}
	a.Config.Tags[idx] = model.Tag{ID: id, TagInput: input}
	a.RebuildMemoryLocked()
	a.logLocked(true, "ui", fmt.Sprintf("Ubah %s[u%d:%s:%d] %q", input.Role, input.UnitID, input.Table, input.Address, input.Name))
	a.persistLocked()
	return nil
}

func (a *App) DeleteTag(id uint64) (model.Tag, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx := a.findTagIndexLocked(id)
	if idx < 0 {
		return model.Tag{}, fmt.Errorf("tag tidak ditemukan")
	}
	removed := a.Config.Tags[idx]
	a.Config.Tags = append(a.Config.Tags[:idx], a.Config.Tags[idx+1:]...)
	a.RebuildMemoryLocked()
	a.logLocked(true, "ui", fmt.Sprintf("Hapus %s[u%d:%s:%d] %q", removed.Role, removed.UnitID, removed.Table, removed.Address, removed.Name))
	a.persistLocked()
	return removed, nil
}

func (a *App) ClearLogs() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Logs = nil
	a.Frames = nil
	a.Stats = Stats{}
	a.touchLocked()
}

func (a *App) ApplySimBatch(updates map[uint64]float64) {
	if len(updates) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	changed := false
	for i := range a.Config.Tags {
		if nv, ok := updates[a.Config.Tags[i].ID]; ok {
			a.Config.Tags[i].Value = nv
			a.ProjectTagLocked(a.Config.Tags[i])
			changed = true
		}
	}
	if changed {
		a.touchLocked()
	}
}
