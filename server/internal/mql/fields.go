package mql

import (
	"slices"
	"strings"

	"github.com/bigint/meridian/server/internal/clickhouse"
)

// The sources that can be read now, and those that can't yet.
const (
	SourceLogs      = "logs"
	SourceBuildLogs = "build_logs"
	SourceHTTP      = "http"
)

var notYet = map[string]bool{"spans": true, "traces": true, "dns": true, "flows": true, "metric": true}

// kind is how a field reads its value and which operators it takes.
type kind int

const (
	kText       kind = iota // text: = != =~ !~
	kUpper                  // text kept in capitals (method, country)
	kLevel                  // debug, info, warn or error; also ordered
	kStream                 // stdout or stderr
	kService                // a service's name or id
	kServer                 // a server's name or id
	kDeployment             // a deployment's id, or #id
	kReplica                // a container id or the start of one
	kStatus                 // a status code, or a class like 5xx
	kDuration               // a time with a unit: 250ms, 1.5s
	kAttr                   // @name: a JSON line's attribute
)

// takes is the operators each kind accepts.
var takes = map[kind][]string{
	kText:       {"=", "!=", "=~", "!~"},
	kUpper:      {"=", "!=", "=~", "!~"},
	kLevel:      {"=", "!=", "=~", "!~", ">", ">=", "<", "<="},
	kStream:     {"=", "!=", "=~", "!~"},
	kService:    {"=", "!=", "=~", "!~"},
	kServer:     {"=", "!=", "=~", "!~"},
	kDeployment: {"=", "!=", ">", ">=", "<", "<="},
	kReplica:    {"=", "!=", "=~", "!~"},
	kStatus:     {"=", "!=", ">", ">=", "<", "<="},
	kDuration:   {"=", "!=", ">", ">=", "<", "<="},
	kAttr:       {"=", "!=", "=~", "!~", ">", ">=", "<", "<="},
}

// field is a name a query can filter on: the column it reads and its kind.
type field struct {
	col  string
	kind kind
}

// The columns, as the tables name them.
const (
	colTS         = "ts"
	colServer     = "server_id"
	colProject    = "project_id"
	colService    = "service_id"
	colDeployment = "deployment_id"
	colReplica    = "replica"
	colStream     = "stream"
	colLevel      = "level"
	colMessage    = "message"
	colAttributes = "attributes"
	colMethod     = "method"
	colHost       = "host"
	colPath       = "path"
	colQuery      = "query"
	colStatus     = "status"
	colDurationUS = "duration_us"
	colRxBytes    = "rx_bytes"
	colTxBytes    = "tx_bytes"
	colClientIP   = "client_ip"
	colCountry    = "country"
	colUserAgent  = "user_agent"
	colProto      = "proto"
	colCFRay      = "cf_ray"
)

// source is what a source reads: its table, the fields it filters on, the
// column its search words look in, what its histogram stacks by, the
// columns a row has, and the expression that tells rows with the same
// timestamp apart.
type source struct {
	table   string
	fields  map[string]field
	attrs   bool // takes @attribute
	search  string
	group   string
	columns []string // a row's fields, in order
	selects string
	hash    string
}

var sources = map[string]source{
	SourceLogs: {
		table: clickhouse.TableLogs,
		fields: map[string]field{
			"service":    {colService, kService},
			"deployment": {colDeployment, kDeployment},
			"replica":    {colReplica, kReplica},
			"server":     {colServer, kServer},
			"stream":     {colStream, kStream},
			"level":      {colLevel, kLevel},
		},
		attrs:   true,
		search:  colMessage,
		group:   colLevel,
		columns: []string{"ts", "level", "service", "server", "replica", "deployment", "stream", "message", "attributes"},
		selects: "server_id, service_id, deployment_id, replica, stream, level, message, attributes",
		hash:    "cityHash64(server_id, project_id, service_id, deployment_id, replica, stream, level, message, mapKeys(attributes), mapValues(attributes))",
	},
	SourceBuildLogs: {
		table: clickhouse.TableBuildLogs,
		fields: map[string]field{
			"service":    {colService, kService},
			"deployment": {colDeployment, kDeployment},
			"level":      {colLevel, kLevel},
		},
		search:  colMessage,
		group:   colLevel,
		columns: []string{"ts", "level", "service", "deployment", "message"},
		selects: "service_id, deployment_id, level, message",
		hash:    "cityHash64(project_id, service_id, deployment_id, level, message)",
	},
	SourceHTTP: {
		table: clickhouse.TableHTTP,
		fields: map[string]field{
			"service":    {colService, kService},
			"deployment": {colDeployment, kDeployment},
			"replica":    {colReplica, kReplica},
			"server":     {colServer, kServer},
			"method":     {colMethod, kUpper},
			"host":       {colHost, kText},
			"path":       {colPath, kText},
			"status":     {colStatus, kStatus},
			"duration":   {colDurationUS, kDuration},
			"country":    {colCountry, kUpper},
			"client_ip":  {colClientIP, kText},
		},
		search: colPath,
		group:  "concat(toString(intDiv(status, 100)), 'xx')",
		columns: []string{
			"ts", "status", "method", "host", "path", "query", "duration_us", "service", "server", "replica",
			"deployment", "client_ip", "country", "user_agent", "proto", "rx_bytes", "tx_bytes", "cf_ray",
		},
		selects: "server_id, service_id, deployment_id, replica, method, host, path, query, status, duration_us, " +
			"rx_bytes, tx_bytes, client_ip, country, user_agent, proto, cf_ray",
		hash: "cityHash64(server_id, project_id, service_id, deployment_id, replica, method, host, path, query, status, " +
			"duration_us, rx_bytes, tx_bytes, client_ip, country, user_agent, proto, cf_ray)",
	},
}

// Sources is the sources a query can read now.
func Sources() []string { return []string{SourceLogs, SourceBuildLogs, SourceHTTP} }

// Columns is a source's row fields, in order.
func Columns(src string) []string { return slices.Clone(sources[src].columns) }

// fieldList is a source's fields for a message, sorted.
func fieldList(src string) string {
	s := sources[src]
	names := make([]string, 0, len(s.fields)+1)
	for n := range s.fields {
		names = append(names, n)
	}
	slices.Sort(names)
	if s.attrs {
		names = append(names, "@<attribute>")
	}
	return strings.Join(names, ", ")
}

// levels are the levels in order of severity.
var levels = []string{"debug", "info", "warn", "error"}

var streams = []string{"stdout", "stderr"}
