package cm

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
)

//go:embed testdata/tcp-get-all.json
var tcpFixture []byte

func TestEveryRealFixturePayloadDecodes(t *testing.T) {
	var fixture map[string]struct {
		Get     string `json:"get"`
		ReplyOp string `json:"reply_op"`
		Hex     string `json:"hex"`
		BCCOK   bool   `json:"bcc_ok"`
	}
	if err := json.Unmarshal(tcpFixture, &fixture); err != nil {
		t.Fatal(err)
	}
	for name, entry := range fixture {
		t.Run(name, func(t *testing.T) {
			if entry.Hex == "" && entry.ReplyOp == "0x10" {
				return
			}
			payload, err := hex.DecodeString(entry.Hex)
			if err != nil {
				t.Fatal(err)
			}
			var requestOp byte
			if _, err := fmt.Sscanf(entry.Get, "0x%x", &requestOp); err != nil {
				t.Fatal(err)
			}
			if _, err := DecodePayload(requestOp, payload); err != nil {
				t.Fatalf("opcode 0x%02x payload %x: %v", requestOp, payload, err)
			}
		})
	}
}
