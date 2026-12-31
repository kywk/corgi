package explain

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
)

func TestExplanation(t *testing.T) {
	kind := errors.New("kind")
	err := fmt.Errorf("wrapped: %w", New(kind, NestedFieldsMissing, Params{"parent": "{fields}", "fields": []string{"a", "b"}}))
	got := Of(err)
	// A value that looks like a placeholder stays as it is.
	if !errors.Is(err, kind) || got.Code != NestedFieldsMissing || got.Detail != "請求內容不符合 API 規格：缺少 {fields} 的 a、b。" || len(got.Params) != 2 {
		t.Fatalf("%+v, %v", got, err)
	}
	if got := Of(New(kind, MountTooLarge, Params{"total": 9, "max": 8})).Detail; got != "掛載的全文合計 9 bytes，超過上限 8 bytes。" {
		t.Fatal(got)
	}
	if got := Of(kind); !reflect.DeepEqual(got, Explanation{}) {
		t.Fatalf("%+v", got)
	}
}

// The console checks its translations against the published list.
func TestContractPublishesEveryMessage(t *testing.T) {
	data, err := os.ReadFile("../../../contracts/openapi-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Components struct {
			Schemas struct {
				ProblemDetail struct {
					Properties struct {
						Code struct {
							Messages map[Code]string `json:"x-messages"`
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if got := spec.Components.Schemas.ProblemDetail.Properties.Code.Messages; !reflect.DeepEqual(got, Messages()) {
		t.Fatalf("x-messages = %v, want %v", got, Messages())
	}
}
