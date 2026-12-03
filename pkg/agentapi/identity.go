package agentapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	CloudAWS   = "aws"
	CloudGCP   = "gcp"
	CloudAzure = "azure"

	MaxIdentityHeader = 16 << 10
)

var ErrInvalidIdentity = errors.New("agentapi: invalid instance identity")

type Identity struct {
	Cloud     string `json:"cloud"`
	Document  string `json:"document,omitempty"`
	Signature string `json:"signature,omitempty"`
	Token     string `json:"token,omitempty"`
}

func (i Identity) Validate() error {
	switch i.Cloud {
	case CloudAWS:
		if i.Document == "" || i.Signature == "" || i.Token != "" {
			return fmt.Errorf("%w: aws requires document and signature only", ErrInvalidIdentity)
		}
	case CloudGCP:
		if i.Token == "" || i.Document != "" || i.Signature != "" {
			return fmt.Errorf("%w: gcp requires token only", ErrInvalidIdentity)
		}
	case CloudAzure:
		if i.Signature == "" || i.Document != "" || i.Token != "" {
			return fmt.Errorf("%w: azure requires signature only", ErrInvalidIdentity)
		}
	default:
		return fmt.Errorf("%w: unknown cloud %q", ErrInvalidIdentity, i.Cloud)
	}
	return nil
}

func EncodeIdentity(i Identity) (string, error) {
	if err := i.Validate(); err != nil {
		return "", err
	}
	b, err := json.Marshal(i)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidIdentity, err)
	}
	s := base64.RawURLEncoding.EncodeToString(b)
	if len(s) > MaxIdentityHeader {
		return "", fmt.Errorf("%w: encoded size %d exceeds %d", ErrInvalidIdentity, len(s), MaxIdentityHeader)
	}
	return s, nil
}

func DecodeIdentity(s string) (Identity, error) {
	var i Identity
	if s == "" || len(s) > MaxIdentityHeader {
		return i, fmt.Errorf("%w: size %d", ErrInvalidIdentity, len(s))
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil {
		return i, fmt.Errorf("%w: %v", ErrInvalidIdentity, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&i); err != nil {
		return Identity{}, fmt.Errorf("%w: %v", ErrInvalidIdentity, err)
	}
	if dec.More() {
		return Identity{}, fmt.Errorf("%w: trailing data", ErrInvalidIdentity)
	}
	if err := i.Validate(); err != nil {
		return Identity{}, err
	}
	return i, nil
}
