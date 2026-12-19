package httpx

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestWriteErrorUsesJSONContract(t *testing.T) {
	recorder := httptest.NewRecorder()
	WriteError(recorder, httpStatusNotFound, "No encontré la ruta. Revisá la URL.")

	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	if recorder.Code != httpStatusNotFound {
		t.Fatalf("status = %d, want %d", recorder.Code, httpStatusNotFound)
	}
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if body["error"] != "No encontré la ruta. Revisá la URL." {
		t.Fatalf("error = %q", body["error"])
	}
}

const httpStatusNotFound = 404
