package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/netip"
	"time"
)

//go:embed providers.json
var table []byte

var (
	title     = "Dynamic DNS" // build.sh sets it from page/plugin.config.js
	pluginDir = "/boot/optional/plugins/ddns"
	runDir    = "/run/mos-ddns"
	socket    = "/var/run/mos-notify.sock"
)

// Field is one setting a provider needs.
type Field struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
}

// Provider is one row of providers.json.
type Provider struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Doc    string  `json:"doc"`
	As     string  `json:"as"`    // ddns-updater has no such provider: the one it is handed as
	Guide  string  `json:"guide"` // the service's own page, where it is the better guide
	Fields []Field `json:"fields"`
}

func providers() []Provider {
	var p []Provider
	if err := json.Unmarshal(table, &p); err != nil {
		panic(err) // the table is part of the program; a test reads it
	}
	return p
}

// Entry is one entry of ddns-updater's config.json, unknown keys included.
type Entry map[string]any

// Options are the plugin's own settings.
type Options struct {
	Enabled  bool     `json:"enabled"`
	Interval int      `json:"interval"`
	Source   string   `json:"source"`
	V4       []string `json:"v4"`
	V6       []string `json:"v6"`
}

type kind int

const (
	passing kind = iota
	unclear
	refused
)

type event struct {
	IP   string    `json:"ip"`
	Time time.Time `json:"time"`
}

type record struct {
	Domain string  `json:"domain"`
	Owner  string  `json:"owner"`
	IPs    []event `json:"ips"`
}

type history struct {
	Records []record `json:"records"`
}

type shown struct {
	Values  map[string]any    `json:"values"`
	Secrets map[string]string `json:"secrets"`
}

type verdict struct {
	Name    string `json:"name"`
	Family  string `json:"family"`
	Public  string `json:"public"`
	Asked   string `json:"asked"`
	Holds   string `json:"holds"`
	Would   string `json:"would"`
	Warning bool   `json:"warning"`
	Reach   string `json:"reach"` // why nobody can reach the address found, "" when they can
}

type askFunc func(context.Context, []string, bool) (netip.Addr, string, error)
type lookupFunc func(context.Context, string, bool) ([]netip.Addr, error)
