package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

// Keys for encrypted disks live here, sealed at rest like other secrets, under
// "diskkey:<LUKS uuid>". A key is only ever sent to the device it was made for.

// unlockRetry is how long the server waits before asking a still-locked disk to unlock again.
const unlockRetry = 5 * time.Minute

type diskKey struct {
	DeviceID string `json:"device_id"`
	Key      string `json:"key"`
	// Recovery is kept only until the disk has been set up; the admin is shown it once.
	Recovery string `json:"recovery,omitempty"`
}

func diskKeySetting(uuid string) string { return "diskkey:" + uuid }

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// newDiskKey makes and stores the keys of a disk about to be encrypted.
func (s *Server) newDiskKey(ctx context.Context, deviceID string) (uuid, recovery string) {
	b := randomBytes(16)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	h := hex.EncodeToString(b)
	uuid = h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
	r := strings.ToUpper(hex.EncodeToString(randomBytes(20)))
	var groups []string
	for i := 0; i < len(r); i += 5 {
		groups = append(groups, r[i:i+5])
	}
	recovery = strings.Join(groups, "-")
	s.setJSON(ctx, diskKeySetting(uuid), diskKey{DeviceID: deviceID, Key: hex.EncodeToString(randomBytes(32)), Recovery: recovery})
	return uuid, recovery
}

// addDiskKeys puts keys into commands as they are handed to the agent, so they are never stored
// in the command history.
func (s *Server) addDiskKeys(ctx context.Context, deviceID string, cmds []api.Command) {
	for i := range cmds {
		c := &cmds[i]
		if c.Action != api.ActionDiskEncrypt && c.Action != api.ActionDiskUnlock {
			continue
		}
		var k diskKey
		if !s.getJSON(ctx, diskKeySetting(c.Args["uuid"]), &k) || k.DeviceID != deviceID {
			continue
		}
		args := map[string]string{"disk_key": k.Key}
		for n, v := range c.Args {
			args[n] = v
		}
		if c.Action == api.ActionDiskEncrypt {
			args["disk_recovery"] = k.Recovery
		}
		c.Args = args
	}
}

// finishDiskEncrypt forgets the recovery key, or the whole key when the disk was never set up.
func (s *Server) finishDiskEncrypt(ctx context.Context, c *api.Command, ok bool) {
	name := diskKeySetting(c.Args["uuid"])
	var k diskKey
	if !s.getJSON(ctx, name, &k) {
		return
	}
	if !ok {
		s.setJSON(ctx, name, diskKey{})
		return
	}
	k.Recovery = ""
	s.setJSON(ctx, name, k)
}

// unlockDisks queues an unlock for each disk the device reports as locked, unless an admin
// locked it on purpose.
func (s *Server) unlockDisks(ctx context.Context, d *store.Device, host api.HostInfo) {
	for _, e := range host.Encrypted {
		if e.Unlocked || e.Off {
			continue
		}
		var k diskKey
		if !s.getJSON(ctx, diskKeySetting(e.UUID), &k) || k.DeviceID != d.ID {
			continue
		}
		if last, ok := s.unlockTried.Load(e.UUID); ok && time.Since(last.(time.Time)) < unlockRetry {
			continue
		}
		s.unlockTried.Store(e.UUID, time.Now())
		if _, err := s.store.CreateCommand(ctx, d.ID, api.ActionDiskUnlock, e.Mountpoint, map[string]string{"uuid": e.UUID, "by": "automatic"}); err != nil {
			s.log.Error("unlock disk", "device", d.Name, "err", err)
		}
	}
}

// encryptedNeeds lists the encrypted mountpoints a worker's volumes live on, on device d.
func encryptedNeeds(p *store.Project, d *store.Device) []string {
	if d == nil {
		return nil
	}
	var out []string
	for _, e := range d.Host.Encrypted {
		for _, v := range p.Runtime.Volumes {
			src, _, _ := strings.Cut(v, ":")
			if strings.HasPrefix(src, "/") && api.PathUnder(src, e.Mountpoint) {
				out = append(out, e.Mountpoint)
				break
			}
		}
	}
	return out
}

// encryptedProblem says why a worker must not be placed on dst: its data is encrypted on src and
// dst has no unlocked encrypted disk at the same path, so it would be written in the clear.
func encryptedProblem(p *store.Project, src, dst *store.Device) error {
next:
	for _, mp := range encryptedNeeds(p, src) {
		for _, e := range dst.Host.Encrypted {
			if e.Mountpoint == mp && e.Unlocked {
				continue next
			}
		}
		return fmt.Errorf("%s keeps data on an encrypted disk at %s, and %s has no unlocked encrypted disk there", p.Name, mp, dst.Name)
	}
	return nil
}
