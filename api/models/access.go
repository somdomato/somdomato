package models

import (
	"net/netip"
	"time"
)

// AccessKind separa visitas ao site de escutas da stream.
type AccessKind string

const (
	AccessSite   AccessKind = "site"
	AccessStream AccessKind = "stream"
)

// AccessSession é uma linha do relatório de acessos.
type AccessSession struct {
	ID          int64
	Kind        AccessKind
	IP          netip.Addr
	UserAgent   string
	Browser     string
	OS          string
	CountryCode string
	Country     string
	RegionCode  string
	Region      string
	City        string
	Target      string // última página ou rádio
	Hits        int
	StartedAt   time.Time
	LastSeenAt  time.Time
	Online      bool
	Banned      bool
}

type BanKind string

const (
	BanIP     BanKind = "ip"
	BanRange  BanKind = "range"
	BanRegion BanKind = "region"
)

type AccessBan struct {
	ID        int64
	Kind      BanKind
	Value     string
	Label     string
	Site      bool
	Stream    bool
	Reason    string
	CreatedBy string
	CreatedAt time.Time
}
