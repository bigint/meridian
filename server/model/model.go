// Package model holds the JSON types of Meridian's API and writes them as TypeScript for the
// web app (`meridian types`, kept in web/lib/api/types.ts).
package model

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/fleet"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/notify"
	"github.com/bigint/meridian/server/service"
	"github.com/google/uuid"
)

// Typescript is the API's types as TypeScript: one exported type per declaration, sorted by
// name.
//
// A struct field is optional (`name?:`) when JSON leaves it out at its zero value (omitzero or
// omitempty), or by its `ts` tag: "optional" drops a pointer's null, "nullable" keeps it.
func Typescript() string {
	decls := declarations()
	names := make(map[reflect.Type]string, len(decls))
	for _, d := range decls {
		names[d.typ] = d.name
	}
	slices.SortFunc(decls, func(a, b declaration) int { return strings.Compare(a.name, b.name) })
	var out strings.Builder
	out.WriteString("// Made by `meridian types`; do not edit.\n")
	for _, d := range decls {
		fmt.Fprintf(&out, "\nexport type %s = %s;\n", d.name, d.body(names))
	}
	return out.String()
}

// A declaration is one TypeScript type. A struct or map is spelled from its Go type, an enum
// from its values, and a type with its own JSON encoding carries its TypeScript in literal.
type declaration struct {
	name    string
	typ     reflect.Type
	values  []any
	literal string
}

// typeOf declares v's type under its Go name, capitalized.
func typeOf(v any) declaration {
	t := reflect.TypeOf(v)
	return declaration{name: exported(t.Name()), typ: t}
}

// typeAs declares v's type under name.
func typeAs(name string, v any) declaration {
	return declaration{name: name, typ: reflect.TypeOf(v)}
}

// enumOf declares an enum under its Go name, capitalized, by its values.
func enumOf(values ...any) declaration {
	t := reflect.TypeOf(values[0])
	return declaration{name: exported(t.Name()), typ: t, values: values}
}

// enumAs declares an enum under name, by its values.
func enumAs(name string, values ...any) declaration {
	return declaration{name: name, typ: reflect.TypeOf(values[0]), values: values}
}

// exported is name with its first letter upper case.
func exported(name string) string {
	r, size := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(r)) + name[size:]
}

// jsonValue is any JSON value.
const jsonValue = "number | string | boolean | Array<JsonValue> | { [key in string]: JsonValue } | null"

// declarations is every type the web app reads or sends. This package's types go by their Go
// names; types from other packages are named for the web.
func declarations() []declaration {
	return []declaration{
		// Audit
		enumOf(AuditKindDeploys, AuditKindServices, AuditKindPeople, auditKindSettings),
		typeOf(AuditPage{}), typeOf(AuditRow{}), typeOf(ListAuditParams{}),

		// Board
		typeOf(AttentionItem{}), typeOf(Board{}), typeOf(BoardCell{}), typeOf(BoardPage{}),
		typeOf(BoardServer{}), typeOf(BoardService{}), typeOf(getBoardParams{}),
		typeOf(GettingStarted{}), typeOf(ServerBoard{}),
		enumAs("DriftState", fleet.StateInSync, fleet.StateMissing, fleet.StateStray, fleet.StateStale, fleet.StateUnknown),

		// Cloudflare
		typeOf(Cloudflare{}), typeOf(CloudflareDomain{}), typeOf(CloudflareRemoved{}),
		typeOf(CloudflareToken{}), typeOf(CloudflareTunnel{}),
		enumOf(DnsStateOk, DnsStatePending, DnsStateProblem, DnsStateOutside),
		enumOf(ToneOk, ToneWarn, ToneBad),

		// Shared
		typeOf(Created{}), typeOf(NamedRef{}), typeOf(StringMap{}),
		{name: "JsonValue", typ: reflect.TypeFor[any](), literal: jsonValue},

		// Database
		typeOf(ClickHouseHealth{}), typeOf(ClickHouseTable{}), typeOf(Database{}),
		typeOf(PostgresHealth{}), typeOf(RetentionInput{}),

		// Deployments
		typeOf(BuildLog{}), typeOf(Deployment{}), typeOf(DeploymentList{}),
		typeOf(listRecentDeploymentsParams{}), typeOf(RecentDeployment{}), typeOf(RecentDeploymentList{}),
		enumAs("DeploymentKind", deploy.KindPush, deploy.KindManual, deploy.KindRollback, deploy.KindRedeploy),
		enumAs("DeploymentStatus", deploy.StatusQueued, deploy.StatusBuilding, deploy.StatusDeploying,
			deploy.StatusActive, deploy.StatusFailed, deploy.StatusCancelled, deploy.StatusRemoved),

		// Explorer
		typeOf(QueryBucket{}), typeOf(QueryError{}), typeOf(QueryHistogram{}),
		typeOf(QueryRequest{}), typeOf(QueryResult{}),
		enumOf(QueryErrorCodeRange, QueryErrorCodePage, QueryErrorCodeLimit),
		enumOf(QueryLevelDebug, QueryLevelInfo, QueryLevelWarn, queryLevelError),
		enumOf(QuerySourceLogs, QuerySourceHTTP),
		enumOf(QueryStatus2xx, QueryStatus3xx, QueryStatus4xx, queryStatus5xx),
		enumOf(queryStreamStdout, QueryStreamStderr),

		// GitHub
		typeOf(GitHubApp{}), typeOf(GitHubAppInput{}), typeOf(GitHubBranchList{}),
		typeOf(GitHubInstallation{}), typeOf(GitHubInstallationList{}), typeOf(GitHubRepo{}),
		typeOf(GitHubRepoList{}), typeOf(GitHubStatus{}),

		// History
		typeOf(DeployMarker{}), typeOf(HistoryLine{}),
		{name: "HistoryPoint", typ: reflect.TypeFor[HistoryPoint](), literal: "[number, number | null]"},
		enumOf(rangeHour, RangeSixHours, RangeDay, RangeWeek, RangeMonth),
		enumOf(ScopeFleet, ScopeServer, ScopeProject, ScopeService),
		typeOf(HistorySeries{}), typeOf(HistorySeriesParams{}), typeOf(HistorySummary{}),
		typeOf(HistorySummaryParams{}), typeOf(HistoryTile{}), typeOf(HistoryTop{}),
		typeOf(HistoryTopParams{}), typeOf(HistoryTopRow{}),
		enumOf(UnitCores, UnitPercent, UnitBytes, UnitMilliseconds, UnitCount),
		typeOf(HistoryWarning{}),
		enumOf(warningRangeShortened, warningMetricUnavailable),
		enumOf(SeriesByService, SeriesByServer, SeriesByReplica, SeriesByStatusClass),
		enumOf(TileKeyRequests, TileKeyErrorRate, TileKeyP95, TileKeyCPU, TileKeyMemory, TileKeyEgress),
		enumOf(TopByService, TopByCountry, topByStatus),

		// Jump
		enumOf(JumpKindService, JumpKindServer, JumpKindProject),
		typeOf(JumpResult{}), typeOf(JumpResults{}),

		// Logs
		typeOf(LogContainers{}), typeOf(LogPlacement{}), typeOf(LogSource{}),
		enumOf(LogStreamLogs, LogStreamTraffic),
		typeOf(LogView{}), typeOf(PlacementLogView{}), typeOf(TrafficView{}),

		// World map
		typeOf(GetMapParams{}), typeOf(MapHub{}), typeOf(MapPath{}), typeOf(MapSite{}), typeOf(WorldMap{}),

		// Notifications
		typeOf(EmailChannel{}), typeOf(EmailChannelInput{}), typeOf(EmailTestSent{}),
		typeOf(Notifications{}), typeOf(ProjectNotifications{}),
		enumAs("NotificationKind", notify.KindEmail),
		typeAs("NotificationSwitches", notify.Switches{}),

		// Projects
		typeOf(LastDeploy{}), typeOf(Project{}), typeOf(ProjectDetail{}), typeOf(ProjectInput{}),
		typeOf(ProjectLayoutInput{}), typeOf(ProjectLinks{}), typeOf(ProjectList{}),
		typeOf(ServiceLink{}), typeOf(servicePosition{}),

		// Servers
		typeOf(BuildsRequest{}), typeOf(EdgeRequest{}),
		enumOf(heaviestByCPU, HeaviestByMemory),
		typeOf(HeavyContainer{}), typeOf(LocationRequest{}), typeOf(LogShipping{}), typeOf(RegionInfo{}),
		typeOf(RegionRequest{}), typeOf(ServerDetail{}), typeOf(ServerHeaviest{}),
		typeOf(ServerHeaviestParams{}), typeOf(ServerList{}), typeOf(ServerSummary{}),

		// Services
		typeOf(DomainInput{}), typeOf(DraftInput{}), typeOf(Position{}), typeOf(RegistryCredentials{}),
		typeOf(RegistrySignIn{}),
		typeOf(ServiceDetail{}), typeOf(ServiceInput{}), typeOf(ServiceNodesInput{}),
		typeOf(ServiceProjectInput{}), typeOf(ServiceSummary{}), typeOf(Variables{}),
		typeOf(VolumeDetail{}), typeOf(VolumeInput{}), typeOf(VolumeSummary{}),
		enumAs("RestartPolicy", proto.RestartPolicyNo, proto.RestartPolicyOnFailure, proto.RestartPolicyAlways),
		typeAs("ServiceRestart", service.Restart{}), typeAs("ServiceSettings", service.Settings{}),
		typeAs("ServiceSource", service.Source{}), typeAs("ServiceVolume", service.Volume{}),
		enumAs("SourceKind", service.SourceKindRepo, service.SourceKindImage),

		// Session and users
		typeOf(auth.FirstRunRequest{}), typeOf(FirstRunState{}), typeOf(SessionInfo{}),
		typeOf(SignInRequest{}), typeOf(User{}),
		typeOf(AcceptLinkRequest{}), typeOf(LinkSent{}), typeOf(InviteRequest{}), typeOf(InviteRow{}),
		typeOf(LinkInfo{}), typeOf(RoleRequest{}), typeOf(UserList{}), typeOf(UserRow{}),
		enumAs("Role", auth.RoleViewer, auth.RoleMember, auth.RoleAdmin, auth.RoleOwner),

		// Settings
		typeOf(HubLocation{}), typeOf(HubLocationRequest{}), typeOf(Settings{}), typeOf(auth.UserSettingsRequest{}),

		// Join tokens
		enumOf(JoinRoleBuilder, JoinRoleNode),
		typeOf(JoinTokenCreated{}), typeOf(JoinTokenInput{}),

		// Live pages
		typeAs("LiveBatch", hub.Sourced{}), typeAs("LiveContainerStats", hub.ContainerStats{}),
		typeAs("LiveHost", hub.Host{}), typeAs("LiveLine", hub.Line{}), typeAs("LiveStats", hub.Stats{}),
	}
}

// body is the declaration's TypeScript, naming declared types by names.
func (d declaration) body(names map[reflect.Type]string) string {
	switch {
	case d.literal != "":
		return d.literal
	case d.values != nil:
		return tsUnion(d.values)
	case d.typ.Kind() == reflect.Struct:
		return "{ " + strings.Join(tsFields(d.typ, names), ", ") + ", }"
	case d.typ.Kind() == reflect.Map:
		return "{ [key in string]: " + tsType(d.typ.Elem(), names) + " }"
	}
	panic("types: no TypeScript for " + d.name)
}

// tsUnion is the values as JSON, any one of them.
func tsUnion(values []any) string {
	words := make([]string, 0, len(values))
	for _, value := range values {
		word, err := json.Marshal(value)
		if err != nil {
			panic(fmt.Sprintf("types: write %v: %v", value, err))
		}
		words = append(words, string(word))
	}
	return strings.Join(words, " | ")
}

// tsFields is a struct's fields as JSON writes them: its own, then those of the structs
// embedded in it.
func tsFields(t reflect.Type, names map[reflect.Type]string) []string {
	var own, embedded []string
	for f := range t.Fields() {
		tag := f.Tag.Get("json")
		if !f.IsExported() || tag == "-" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		opts := strings.Split(options, ",")
		if slices.Contains(opts, "embed") || (f.Anonymous && name == "") {
			inner := f.Type
			if inner.Kind() == reflect.Pointer {
				inner = inner.Elem()
			}
			embedded = append(embedded, tsFields(inner, names)...)
			continue
		}
		if name == "" {
			name = f.Name
		}
		var optional, nullable bool
		switch f.Tag.Get("ts") {
		case "optional":
			optional = true
		case "nullable":
			optional, nullable = true, true
		case "":
			optional = slices.Contains(opts, "omitzero") || slices.Contains(opts, "omitempty")
		default:
			panic("types: unknown ts tag on " + t.Name() + "." + f.Name)
		}
		ft := f.Type
		if optional && !nullable && ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if optional {
			name += "?"
		}
		own = append(own, name+": "+tsType(ft, names))
	}
	return append(own, embedded...)
}

// tsType is how a field's type reads in TypeScript: a declared type by its name, else spelled
// out.
func tsType(t reflect.Type, names map[reflect.Type]string) string {
	if name, ok := names[t]; ok {
		return name
	}
	switch t {
	case reflect.TypeFor[jsontext.Value]():
		return "JsonValue"
	case reflect.TypeFor[time.Time](), reflect.TypeFor[uuid.UUID]():
		return "string"
	case reflect.TypeFor[proto.LineStream]():
		return tsUnion([]any{proto.LineStreamOut, proto.LineStreamErr})
	}
	switch t.Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number"
	case reflect.String:
		return "string"
	case reflect.Pointer:
		return tsType(t.Elem(), names) + " | null"
	case reflect.Slice, reflect.Array:
		return "Array<" + tsType(t.Elem(), names) + ">"
	case reflect.Map:
		return "{ [key in string]: " + tsType(t.Elem(), names) + " }"
	case reflect.Interface:
		return "JsonValue"
	}
	panic("types: no TypeScript for " + t.String())
}

// ShortID is the last 8 hex digits: a v7 id leads with its time, so its tail is the random
// part.
func ShortID(id uuid.UUID) string {
	text := strings.ReplaceAll(id.String(), "-", "")
	return text[len(text)-8:]
}

// setWord sets *v to text when text is one of words, the values an enum's JSON may take.
func setWord[T ~string](v *T, text []byte, kind string, words ...T) error {
	word := T(text)
	if !slices.Contains(words, word) {
		return &proto.UnknownWord{Kind: kind, Word: string(text)}
	}
	*v = word
	return nil
}
