package gateway

import (
	"hash/crc32"
	"regexp"
)

const (
	projectKeyPrefix           = "gw_project_"
	projectKeyFormatV2         = "v2"
	projectKeyChecksumAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var projectKeyV2Pattern = regexp.MustCompile(`^` + projectKeyPrefix + `([A-Za-z0-9_-]{42}[AEIMQUYcgkosw048])_([0-9A-Za-z]{6})$`)

func newProjectKeyToken() (string, error) {
	key, err := randomID(projectKeyPrefix)
	if err != nil {
		return "", err
	}
	return key + "_" + projectKeyChecksum(key[len(projectKeyPrefix):]), nil
}

func validProjectKeyV2(token string) bool {
	parts := projectKeyV2Pattern.FindStringSubmatch(token)
	return parts != nil && parts[2] == projectKeyChecksum(parts[1])
}

func projectKeyChecksum(body string) string {
	value := crc32.ChecksumIEEE([]byte(body))
	var encoded [6]byte
	for i := len(encoded) - 1; i >= 0; i-- {
		encoded[i] = projectKeyChecksumAlphabet[value%62]
		value /= 62
	}
	return string(encoded[:])
}
