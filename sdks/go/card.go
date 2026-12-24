package corgi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// ErrUnverifiedCard means no key in Client.CardKeys signed the Agent Card.
var ErrUnverifiedCard = errors.New("unverified agent card")

// VerifyCard checks the signatures of an Agent Card offline. One valid Ed25519
// signature by a key in jwks is enough. Pass the exact bytes from GetCard.
func VerifyCard(card []byte, jwks JWKS) bool {
	value, err := strictJSON(card)
	fields, _ := value.(map[string]any)
	if err != nil || fields == nil {
		return false
	}
	signatures, _ := fields["signatures"].([]any)
	delete(fields, "signatures")
	payload := base64.RawURLEncoding.EncodeToString(appendJCS(nil, fields))
	for _, item := range signatures {
		entry, _ := item.(map[string]any)
		protected, _ := entry["protected"].(string)
		signature, _ := entry["signature"].(string)
		header, err := strictJSON(decode(protected))
		fields, _ := header.(map[string]any)
		if err == nil && verifyJWS(fields, protected+"."+payload, signature, jwks) {
			return true
		}
	}
	return false
}

func (c *Client) cardPath(a Agent) (string, error) {
	if _, err := c.a2aPath(a, ""); err != nil {
		return "", err
	}
	return strings.TrimPrefix(a.CardURL, c.base), nil
}

// GetCard returns the exact bytes of the Agent Card. With CardKeys set, it
// returns ErrUnverifiedCard unless the card passes VerifyCard.
func (c *Client) GetCard(ctx context.Context, a Agent) (json.RawMessage, error) {
	path, err := c.cardPath(a)
	if err != nil {
		return nil, err
	}
	raw, err := c.read(ctx, "GET", path, nil, nil)
	if err != nil {
		return nil, err
	}
	if c.CardKeys != nil && !VerifyCard(raw, *c.CardKeys) {
		return nil, ErrUnverifiedCard
	}
	return validJSON(raw)
}

func (c *Client) cardObject(ctx context.Context, a Agent) (card Object, err error) {
	if c.CardKeys != nil {
		raw, err := c.GetCard(ctx, a)
		if err != nil {
			return nil, err
		}
		err = json.Unmarshal(raw, &card)
		return card, err
	}
	path, err := c.cardPath(a)
	if err != nil {
		return nil, err
	}
	_, err = c.request(ctx, "GET", path, nil, nil, &card)
	return card, err
}
