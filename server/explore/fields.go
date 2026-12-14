package explore

import (
	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/model"
)

// These constants are the only names that reach the SQL text.

func levelName(level model.QueryLevel) string {
	switch level {
	case model.QueryLevelDebug:
		return "debug"
	case model.QueryLevelInfo:
		return "info"
	case model.QueryLevelWarn:
		return "warn"
	default:
		return "error"
	}
}

func streamName(stream model.QueryStream) string {
	if stream == model.QueryStreamStderr {
		return "stderr"
	}
	return "stdout"
}

func statusLow(status model.QueryStatus) uint16 {
	switch status {
	case model.QueryStatus2xx:
		return 200
	case model.QueryStatus3xx:
		return 300
	case model.QueryStatus4xx:
		return 400
	default:
		return 500
	}
}

func table(source model.QuerySource) string {
	if source == model.QuerySourceHTTP {
		return clickhouse.TableHTTP
	}
	return clickhouse.TableLogs
}

// searchCol: each has an n-gram index on its lowercased text, which the search's SQL is
// shaped for.
func searchCol(source model.QuerySource) string {
	if source == model.QuerySourceHTTP {
		return "path"
	}
	return "message"
}

func group(source model.QuerySource) string {
	if source == model.QuerySourceHTTP {
		return "concat(toString(intDiv(status, 100)), 'xx')"
	}
	return "level"
}

func selects(source model.QuerySource) string {
	if source == model.QuerySourceHTTP {
		return "server_id, service_id, deployment_id, replica, method, host, path, query, status, duration_us, " +
			"rx_bytes, tx_bytes, client_ip, country, user_agent, proto, cf_ray, trace"
	}
	return "server_id, service_id, deployment_id, replica, stream, level, message, attributes"
}

// rowHash tells apart rows with the same timestamp, so a cursor can point between them.
func rowHash(source model.QuerySource) string {
	if source == model.QuerySourceHTTP {
		return "cityHash64(server_id, project_id, service_id, deployment_id, replica, method, host, path, query, " +
			"status, duration_us, rx_bytes, tx_bytes, client_ip, country, user_agent, proto, cf_ray)"
	}
	return "cityHash64(server_id, project_id, service_id, deployment_id, replica, stream, level, message, " +
		"mapKeys(attributes), mapValues(attributes))"
}
