package gateway

import (
	"encoding/json"

	"github.com/whippet/corgi/internal/gateway/a2aparams"
)

func decodeA2AParams(raw json.RawMessage, dst any) error {
	err := a2aparams.Decode(raw, dst)
	if fault, ok := err.(a2aparams.InvalidParamsError); ok {
		return invalid(fault.Error())
	}
	return err
}
