package model

type SimMode string

const (
	SimRandom SimMode = "random"
	SimSine   SimMode = "sine"
	SimRamp   SimMode = "ramp"
	SimToggle SimMode = "toggle"
)

type Simulation struct {
	Mode    SimMode `json:"mode"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	PeriodS float64 `json:"period_s"`
}

type TagRef struct {
	Table     Table  `json:"table"`
	Address   uint16 `json:"address"`
	BitOffset *uint8 `json:"bit_offset,omitempty"`
}

type Feedback struct {
	Table     Table  `json:"table"`
	Address   uint16 `json:"address"`
	BitOffset *uint8 `json:"bit_offset,omitempty"`
	TravelMs  uint64 `json:"travel_ms"`
}

type TagInput struct {
	UnitID       uint8       `json:"unit_id"`
	Role         Role        `json:"role"`
	Table        Table       `json:"table"`
	Address      uint16      `json:"address"`
	BitOffset    *uint8      `json:"bit_offset,omitempty"`
	DataType     DataType    `json:"data_type"`
	WordOrder    string      `json:"word_order,omitempty"`
	Name         string      `json:"name"`
	Unit         string      `json:"unit,omitempty"`
	Value        float64     `json:"value"`
	Scale        float64     `json:"scale,omitempty"`
	Offset       float64     `json:"offset,omitempty"`
	Invert       bool        `json:"invert,omitempty"`
	Exception    uint8       `json:"exception,omitempty"`
	Sim          *Simulation `json:"sim,omitempty"`
	Feedback     *Feedback   `json:"feedback,omitempty"`
	LR           *TagRef     `json:"lr,omitempty"`
	Local        bool        `json:"local,omitempty"`
	CloseAddress *uint16     `json:"close_address,omitempty"`
	OpenValue    *float64    `json:"open_value,omitempty"`
	CloseValue   *float64    `json:"close_value,omitempty"`
	PulseMs      uint64      `json:"pulse_ms,omitempty"`
}

type Tag struct {
	ID uint64 `json:"id"`
	TagInput
}

type Settings struct {
	BindIP               string    `json:"bind_ip"`
	Port                 uint16    `json:"port"`
	DefaultUnitID        uint8     `json:"default_unit_id"`
	WordOrder            WordOrder `json:"word_order"`
	UnmappedPolicy       string    `json:"unmapped_policy"`
	LocalRejectException uint8     `json:"local_reject_exception"`
	ResponseDelayMs      uint32    `json:"response_delay_ms"`
	DropEveryN           uint32    `json:"drop_every_n"`
	Offline              bool      `json:"offline"`
}

type Config struct {
	Settings Settings `json:"settings"`
	Tags     []Tag    `json:"tags"`
	NextID   uint64   `json:"next_id"`
}

type Export struct {
	Settings Settings   `json:"settings"`
	Tags     []TagInput `json:"tags"`
}
