package agent

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/Maffewem/Orchestrator/internal/api"
)

// encryptedPath records which encrypted disks belong where. It holds no keys.
var encryptedPath = "/var/lib/orchestrator-agent/encrypted.json"

type encryptedRecord struct {
	UUID       string `json:"uuid"`
	Mountpoint string `json:"mountpoint"`
	Off        bool   `json:"off,omitempty"`
	// File is the container file of a volume on the system disk; empty for a whole disk or partition.
	File   string `json:"file,omitempty"`
	SizeGB int    `json:"size_gb,omitempty"`
}

func loadEncrypted() []encryptedRecord {
	var out []encryptedRecord
	if raw, err := os.ReadFile(encryptedPath); err == nil {
		json.Unmarshal(raw, &out)
	}
	return out
}

func saveEncrypted(records []encryptedRecord) error {
	raw, err := json.Marshal(records)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(encryptedPath), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(encryptedPath+".tmp", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(encryptedPath+".tmp", encryptedPath)
}

// encryptedMounts is what the heartbeat reports.
func encryptedMounts(isMounted func(string) bool) []api.EncryptedMount {
	var out []api.EncryptedMount
	for _, r := range loadEncrypted() {
		out = append(out, api.EncryptedMount{UUID: r.UUID, Mountpoint: r.Mountpoint, Off: r.Off, File: r.File != "", SizeGB: r.SizeGB, Unlocked: !r.Off && isMounted(r.Mountpoint)})
	}
	return out
}
