package reconcile

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"

	"github.com/bigint/meridian/node/client"
	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// invalidReportError is a report Meridian refused as invalid: sending it again never works.
type invalidReportError struct {
	Message string
}

func (e *invalidReportError) Error() string {
	return fmt.Sprintf("POST %s: status 400: %s", proto.ReportsPath, e.Message)
}

type meridianAPI struct {
	Meridian *proto.Meridian
	// No request timeout: a volume's data takes as long as it takes.
	Transfer *proto.Meridian
}

func newMeridianAPI(meridian *proto.Meridian, transfer *proto.Meridian) *meridianAPI {
	return &meridianAPI{Meridian: meridian, Transfer: transfer}
}

func (a *meridianAPI) SendVolume(ctx context.Context, deployment uuid.UUID, archive io.Reader) error {
	path := proto.VolumesPath + "/" + deployment.String()
	request, err := a.Transfer.Request(ctx, http.MethodPut, path, archive)
	if err != nil {
		return proto.NewSendError(http.MethodPut, path, err)
	}
	request.Header.Set("Content-Type", "application/x-tar")
	response, err := apiSend(a.Transfer, request, http.MethodPut, path)
	if err != nil {
		return err
	}
	response.Body.Close()
	return apiSuccess(response, http.MethodPut, path)
}

func (a *meridianAPI) VolumeFailed(ctx context.Context, deployment uuid.UUID, message string) error {
	path := proto.VolumesPath + "/" + deployment.String() + "/failed"
	body, err := json.Marshal(struct {
		Error string `json:"error"`
	}{message})
	if err != nil {
		return proto.NewSendError(http.MethodPost, path, err)
	}
	request, err := a.Meridian.Request(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return proto.NewSendError(http.MethodPost, path, err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := apiSend(a.Meridian, request, http.MethodPost, path)
	if err != nil {
		return err
	}
	response.Body.Close()
	return apiSuccess(response, http.MethodPost, path)
}

// FetchVolume is the volume's data; the caller closes the body.
func (a *meridianAPI) FetchVolume(ctx context.Context, deployment uuid.UUID) (*http.Response, error) {
	path := proto.VolumesPath + "/" + deployment.String()
	request, err := a.Transfer.Request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, proto.NewSendError(http.MethodGet, path, err)
	}
	response, err := apiSend(a.Transfer, request, http.MethodGet, path)
	if err != nil {
		return nil, err
	}
	if err := apiSuccess(response, http.MethodGet, path); err != nil {
		response.Body.Close()
		return nil, err
	}
	return response, nil
}

func (a *meridianAPI) Report(ctx context.Context, report proto.Report) error {
	path := proto.ReportsPath
	body, err := json.Marshal(report)
	if err != nil {
		return proto.NewSendError(http.MethodPost, path, err)
	}
	request, err := a.Meridian.Request(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return proto.NewSendError(http.MethodPost, path, err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := apiSend(a.Meridian, request, http.MethodPost, path)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusBadRequest {
		return &invalidReportError{Message: client.RefusalReason(client.ReadAnswer(response))}
	}
	response.Body.Close()
	return apiSuccess(response, http.MethodPost, path)
}

func apiSend(client *proto.Meridian, request *http.Request, method, path string) (*http.Response, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, proto.NewSendError(method, path, err)
	}
	return response, nil
}

func apiSuccess(response *http.Response, method, path string) error {
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}
	return proto.NewStatusError(method, path, response.StatusCode)
}
