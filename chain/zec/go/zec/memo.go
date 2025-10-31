package zec

import (
	"fmt"
	"strings"
)

const maxShieldedMemoBytes = 512

// normalizeMemo trims trailing null bytes, enforces the 512-byte limit, and
// returns the memo as a string. An empty memo is reported as "" with no error.
func normalizeMemo(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	if len(raw) > maxShieldedMemoBytes {
		return "", fmt.Errorf("shielded memo exceeds %d bytes", maxShieldedMemoBytes)
	}
	memo := string(raw)
	memo = strings.TrimRight(memo, "\x00")
	if len(memo) > maxShieldedMemoBytes {
		return "", fmt.Errorf("shielded memo exceeds %d bytes after trimming", maxShieldedMemoBytes)
	}
	return memo, nil
}

// DecryptSaplingMemo returns the decrypted memo text if found. When no memo can
// be decrypted, it returns "" with no error.
func DecryptSaplingMemo(txBytes, ivkBytes []byte, minedHeight uint32, network Network) (string, error) {
	raw, err := TryDecryptSaplingMemo(txBytes, ivkBytes, minedHeight, network)
	if err != nil {
		return "", err
	}
	if raw == nil {
		return "", nil
	}
	return normalizeMemo(*raw)
}

// DecryptOrchardMemo mirrors DecryptSaplingMemo for Orchard shielded outputs.
func DecryptOrchardMemo(txBytes, ivkBytes []byte, minedHeight uint32, network Network) (string, error) {
	raw, err := TryDecryptOrchardMemo(txBytes, ivkBytes, minedHeight, network)
	if err != nil {
		return "", err
	}
	if raw == nil {
		return "", nil
	}
	return normalizeMemo(*raw)
}
