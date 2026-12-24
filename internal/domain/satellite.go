package domain

import "time"

// SatelliteReport carries local edge telemetry and peripheral capabilities advertised
// by a paired cmd/cyberdeck-satellite node.
type SatelliteReport struct {
	NodeID            string    `json:"nodeId,omitempty"`
	Name              string    `json:"name,omitempty"`
	Arch              string    `json:"arch,omitempty"`
	BatteryPct        int       `json:"batteryPct"`
	TempC             float64   `json:"tempC"`
	ChargeGuard       string    `json:"chargeGuard,omitempty"`
	DNSSinkholeActive bool      `json:"dnsSinkholeActive,omitempty"`
	DNSBlockedCount   uint64    `json:"dnsBlockedCount,omitempty"`
	Buttons           []string  `json:"buttons,omitempty"`
	Encoders          []string  `json:"encoders,omitempty"`
	UpdatedAt         time.Time `json:"updatedAt,omitempty"`
}

// SatelliteEvent records a local GPIO button, rotary encoder, or heartbeat event
// emitted by a paired satellite edge node.
type SatelliteEvent struct {
	Kind      string    `json:"kind"` // button | encoder | heartbeat
	Control   string    `json:"control"`
	Value     int       `json:"value,omitempty"`
	MacroID   string    `json:"macroId,omitempty"`
	ArmToken  string    `json:"armToken,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

// SatelliteNodeSnapshot is the public/admin API representation of a federated edge node.
type SatelliteNodeSnapshot struct {
	DeviceID     string           `json:"deviceId"`
	Name         string           `json:"name"`
	Connected    bool             `json:"connected"`
	Report       SatelliteReport  `json:"report"`
	RecentEvents []SatelliteEvent `json:"recentEvents,omitempty"`
	LastSeenAt   time.Time        `json:"lastSeenAt"`
}
