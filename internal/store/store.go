package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

var ErrMalformedCredentials = errors.New("malformed credentials")

type Credentials struct {
	Region                string    `json:"region"`
	AccessToken           string    `json:"access_token"`
	AccessTokenExpiresAt  time.Time `json:"access_token_expires_at"`
	RefreshToken          string    `json:"refresh_token"`
	RefreshTokenExpiresAt time.Time `json:"refresh_token_expires_at"`
}

func ValidRegion(region string) bool {
	switch region {
	case "cn", "as", "us", "eu":
		return true
	default:
		return false
	}
}

type File struct {
	Path string
}

func (f File) Load() (Credentials, error) {
	file, err := os.Open(f.Path)
	if err != nil {
		return Credentials{}, fmt.Errorf("open credentials: %w", err)
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	var credentials Credentials
	if err := decoder.Decode(&credentials); err != nil {
		if malformedJSONError(err) {
			return Credentials{}, fmt.Errorf("%w: decode credentials: %w", ErrMalformedCredentials, err)
		}
		return Credentials{}, fmt.Errorf("decode credentials: %w", err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return Credentials{}, fmt.Errorf("%w: decode credentials: unexpected trailing JSON value", ErrMalformedCredentials)
		}
		if malformedJSONError(err) {
			return Credentials{}, fmt.Errorf("%w: decode credentials trailing data: %w", ErrMalformedCredentials, err)
		}
		return Credentials{}, fmt.Errorf("decode credentials trailing data: %w", err)
	}
	credentials.AccessTokenExpiresAt = credentials.AccessTokenExpiresAt.UTC()
	credentials.RefreshTokenExpiresAt = credentials.RefreshTokenExpiresAt.UTC()
	return credentials, nil
}

func malformedJSONError(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var syntaxError *json.SyntaxError
	if errors.As(err, &syntaxError) {
		return true
	}
	var typeError *json.UnmarshalTypeError
	return errors.As(err, &typeError)
}

func (f File) Save(credentials Credentials) error {
	directory := filepath.Dir(f.Path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create credentials directory: %w", err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return fmt.Errorf("set credentials directory permissions: %w", err)
	}
	credentials.AccessTokenExpiresAt = credentials.AccessTokenExpiresAt.UTC()
	credentials.RefreshTokenExpiresAt = credentials.RefreshTokenExpiresAt.UTC()
	if err := ReplaceJSONFile(f.Path, credentials); err != nil {
		return fmt.Errorf("save credentials: %w", err)
	}
	return nil
}
