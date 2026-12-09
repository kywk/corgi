package gateway

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

func TestProjectKeyV2Vectors(t *testing.T) {
	data, err := os.ReadFile("../../contracts/fixtures/consumer-governance/key-format.json")
	if err != nil {
		t.Fatal("read frozen Key format vectors")
	}
	var fixture struct {
		Prefix, Pattern, Alphabet string
		Vectors                   []struct {
			BodyHex  string `json:"body_hex"`
			Checksum string
		}
	}
	if json.Unmarshal(data, &fixture) != nil || len(fixture.Vectors) == 0 ||
		fixture.Prefix != projectKeyPrefix || fixture.Pattern != projectKeyV2Pattern.String() || fixture.Alphabet != projectKeyChecksumAlphabet {
		t.Fatal("v2 implementation disagrees with the frozen format")
	}
	for i, vector := range fixture.Vectors {
		raw, err := hex.DecodeString(vector.BodyHex)
		if err != nil || len(raw) != 32 {
			t.Fatalf("invalid format vector %d", i)
		}
		body := base64.RawURLEncoding.EncodeToString(raw)
		candidate := fixture.Prefix + body + "_" + vector.Checksum
		if !validProjectKeyV2(candidate) || len(candidate) != 61 {
			t.Errorf("v2 validation rejected format vector %d", i)
		}
		nonCanonicalBody := body[:len(body)-1] + "B"
		if validProjectKeyV2(fixture.Prefix+nonCanonicalBody+"_"+projectKeyChecksum(nonCanonicalBody)) ||
			validProjectKeyV2(candidate[:len(candidate)-1]) || validProjectKeyV2(corruptProjectKeyChecksum(candidate)) ||
			validProjectKeyV2(fixture.Prefix+body) {
			t.Errorf("v2 validation accepted an invalid form of vector %d", i)
		}
	}
}

func corruptProjectKeyChecksum(candidate string) string {
	replacement := "0"
	if candidate[len(candidate)-1] == '0' {
		replacement = "1"
	}
	return candidate[:len(candidate)-1] + replacement
}
