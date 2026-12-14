package model

import "github.com/google/uuid"

// QueryRequest: blank cursors, missing filters and a missing limit or histogram are left out.
type QueryRequest struct {
	Source  QuerySource `json:"source"`
	Service *uuid.UUID  `json:"service" ts:"optional"`
	// logs and http only
	Server     *uuid.UUID `json:"server" ts:"optional"`
	Deployment *uuid.UUID `json:"deployment" ts:"optional"`
	// logs and http only: the start of a container id
	Replica string `json:"replica" ts:"nullable"`
	// logs: any of these levels; every level when empty or left out
	Levels []QueryLevel `json:"levels" ts:"nullable"`
	// logs only
	Stream *QueryStream `json:"stream" ts:"optional"`
	// http only: any of these classes; every status when empty or left out
	Status []QueryStatus `json:"status" ts:"nullable"`
	// Text the message (logs) or path (http) holds, any case
	Search string `json:"search" ts:"nullable"`
	From   int64  `json:"from"`
	// Unix seconds; rows before it
	To int64 `json:"to"`
	// A cursor from an earlier page: the rows older than it
	Before string `json:"before" ts:"nullable"`
	// Rows a page; 100 when left out
	Limit *int64 `json:"limit" ts:"optional"`
	// Count the histogram; true when left out. False returns only its step.
	Histogram *bool `json:"histogram" ts:"optional"`
}

type QuerySource string

const (
	QuerySourceLogs QuerySource = "logs"
	QuerySourceHTTP QuerySource = "http"
)

func (s *QuerySource) UnmarshalText(text []byte) error {
	return setWord(s, text, "query source", QuerySourceLogs, QuerySourceHTTP)
}

type QueryLevel string

const (
	QueryLevelDebug QueryLevel = "debug"
	QueryLevelInfo  QueryLevel = "info"
	QueryLevelWarn  QueryLevel = "warn"
	queryLevelError QueryLevel = "error"
)

func (l *QueryLevel) UnmarshalText(text []byte) error {
	return setWord(l, text, "query level", QueryLevelDebug, QueryLevelInfo, QueryLevelWarn, queryLevelError)
}

type QueryStream string

const (
	queryStreamStdout QueryStream = "stdout"
	QueryStreamStderr QueryStream = "stderr"
)

func (s *QueryStream) UnmarshalText(text []byte) error {
	return setWord(s, text, "query stream", queryStreamStdout, QueryStreamStderr)
}

type QueryStatus string

const (
	QueryStatus2xx QueryStatus = "2xx"
	QueryStatus3xx QueryStatus = "3xx"
	QueryStatus4xx QueryStatus = "4xx"
	queryStatus5xx QueryStatus = "5xx"
)

func (s *QueryStatus) UnmarshalText(text []byte) error {
	return setWord(s, text, "query status", QueryStatus2xx, QueryStatus3xx, QueryStatus4xx, queryStatus5xx)
}

// QueryResult: each row is the source's own columns; keys are written sorted.
type QueryResult struct {
	Source QuerySource `json:"source"`
	// Newest first: id (its cursor), ts, service, service_id and deployment, plus the source's own columns.
	Rows []map[string]any `json:"rows"`
	// The cursor for older rows; absent when this page reaches the start of the range
	Before *string `json:"before,omitzero"`
	// Unix seconds: the range's start, when this page reaches it
	Oldest *int64 `json:"oldest,omitzero"`
	// Unix seconds; later than asked when the range was shortened
	From      int64            `json:"from"`
	To        int64            `json:"to"`
	Histogram QueryHistogram   `json:"histogram"`
	Warnings  []HistoryWarning `json:"warnings"`
}

// QueryHistogram is rows by level or status class over about 60 steps.
type QueryHistogram struct {
	// Seconds
	Step    int64         `json:"step"`
	Buckets []QueryBucket `json:"buckets"`
}

type QueryBucket struct {
	// The step's start, Unix seconds
	T int64 `json:"t"`
	// Rows by level or by status class (2xx)
	Counts map[string]int64 `json:"counts"`
}

type QueryErrorCode string

const (
	QueryErrorCodeRange QueryErrorCode = "E_RANGE"
	QueryErrorCodePage  QueryErrorCode = "E_PAGE"
	QueryErrorCodeLimit QueryErrorCode = "E_LIMIT"
)

// QueryError is a request the explorer refuses, answered as JSON: the code says which part to
// change.
type QueryError struct {
	Code    QueryErrorCode `json:"code"`
	Message string         `json:"message"`
}

func NewQueryError(code QueryErrorCode, message string) QueryError {
	return QueryError{Code: code, Message: message}
}

func (e QueryError) Error() string {
	return e.Message
}
