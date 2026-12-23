//go:build linux

package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/Maffewem/Orchestrator/internal/api"
)

// Encrypted disks (LUKS2). The server holds the keys: nothing on the device can open a disk by
// itself, so there is no fstab or crypttab entry. After a restart the disk stays locked until the
// server sends disk.unlock. While locked, the empty mountpoint is marked immutable so Docker can't
// create a worker's folder on the system disk and write there unencrypted.

var (
	luksUUID  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	cpuinfo   = "/proc/cpuinfo"
	keyTmpDir = "/run"
	imageDir  = "/var/lib/orchestrator-agent/encrypted"
)

func mapperName(uuid string) string { return "orch-" + uuid[:8] }

// cipherArgs picks AES where the CPU accelerates it, and Adiantum where it doesn't (Pi 4 and older).
func cipherArgs() []string {
	raw, _ := os.ReadFile(cpuinfo)
	for _, line := range strings.Split(string(raw), "\n") {
		name, val, ok := strings.Cut(line, ":")
		if k := strings.TrimSpace(name); !ok || (k != "Features" && k != "flags") {
			continue
		}
		for _, f := range strings.Fields(val) {
			if f == "aes" {
				return []string{"--cipher", "aes-xts-plain64", "--key-size", "512"}
			}
		}
	}
	return []string{"--cipher", "xchacha12,aes-adiantum-plain64", "--key-size", "256", "--sector-size", "4096"}
}

// setImmutable is best effort: not every filesystem under a mountpoint supports it.
func setImmutable(ctx context.Context, mp string, on bool) {
	flag := "-i"
	if on {
		flag = "+i"
	}
	diskRun(ctx, "", "chattr", flag, mp)
}

func isMountpoint(mp string) bool {
	for _, m := range readMounts() {
		if m.Mountpoint == mp {
			return true
		}
	}
	return false
}

// spaceReserve is kept free on the system disk when a container file is made.
const spaceReserve = 2 << 30

// freeBytes is a variable so tests can fake it.
var freeBytes = func(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

// makeImage reserves the whole container file up front, so the volume can't run out of room later.
func makeImage(ctx context.Context, uuid string, gb int) (string, error) {
	if err := os.MkdirAll(imageDir, 0o700); err != nil {
		return "", err
	}
	if free := freeBytes(imageDir); int64(gb)<<30 > free-spaceReserve {
		return "", fmt.Errorf("not enough room for %d GB: %.1f GB is free and %d GB is kept spare for the system", gb, float64(free)/(1<<30), spaceReserve>>30)
	}
	file := filepath.Join(imageDir, uuid+".img")
	if _, err := diskRun(ctx, "", "fallocate", "-l", strconv.Itoa(gb)+"G", file); err != nil {
		os.Remove(file)
		return "", err
	}
	return file, os.Chmod(file, 0o600)
}

// openAndMount unlocks dev and mounts it at mp.
func openAndMount(ctx context.Context, dev, uuid, key, mp string) error {
	mapper := "/dev/mapper/" + mapperName(uuid)
	if _, err := os.Stat(mapper); err != nil {
		if _, err := diskRun(ctx, key, "cryptsetup", "open", "--type", "luks2", "--key-file", "-", dev, mapperName(uuid)); err != nil {
			return err
		}
	}
	setImmutable(ctx, mp, false) // so an existing, empty directory can be checked and reused
	if err := ensureEmptyDir(mp); err != nil {
		return err
	}
	setImmutable(ctx, mp, true)
	_, err := diskRun(ctx, "", "mount", "-t", "ext4", mapper, mp)
	return err
}

func diskEncrypt(ctx context.Context, args map[string]string) (string, error) {
	dev, mp, uuid := args["device"], args["mountpoint"], args["uuid"]
	key, recovery := args["disk_key"], args["disk_recovery"]
	// Without a device, the volume is a container file and nothing gets erased.
	gb, _ := strconv.Atoi(args["size_gb"])
	file := dev == ""
	if file && (gb < 1 || gb > 4096) {
		return "", errors.New("choose a size between 1 and 4096 GB")
	}
	if !file && args["confirm"] != dev {
		return "", errors.New("not confirmed: the confirmation must equal the device path")
	}
	if !luksUUID.MatchString(uuid) || key == "" || recovery == "" {
		return "", errors.New("the server sent no key for this disk")
	}
	if err := checkMountpoint(mp); err != nil {
		return "", err
	}
	if !file {
		rep, _, err := diskReport(ctx)
		if err != nil {
			return "", err
		}
		if err := guardWrite(rep, dev, api.ActionDiskFormat); err != nil {
			return "", err
		}
		d, v, whole := findVolume(rep, dev)
		if whole && len(d.Partitions) > 0 {
			return "", fmt.Errorf("%s has partitions; encrypt one of them, or re-partition the disk first", dev)
		}
		if v.Mountpoint != "" {
			return "", fmt.Errorf("%s is mounted; unmount it first", dev)
		}
	}
	for _, m := range readMounts() {
		if m.Mountpoint == mp {
			return "", fmt.Errorf("something is already mounted at %s", mp)
		}
	}
	records := loadEncrypted()
	for _, r := range records {
		if r.Mountpoint == mp {
			return "", fmt.Errorf("another encrypted disk already uses %s", mp)
		}
	}
	for _, tool := range []string{"cryptsetup", "mkfs.ext4"} {
		if _, err := exec.LookPath(tool); err != nil {
			return "", fmt.Errorf("%s is not installed on this device", tool)
		}
	}
	if err := ensureEmptyDir(mp); err != nil {
		return "", err
	}
	record := encryptedRecord{UUID: uuid, Mountpoint: mp}
	if file {
		path, err := makeImage(ctx, uuid, gb)
		if err != nil {
			return "", err
		}
		dev, record.File, record.SizeGB = path, path, gb
	}
	// A container file that never became a volume is deleted again.
	done := false
	defer func() {
		if !done && record.File != "" {
			os.Remove(record.File)
		}
	}()
	// The recovery key goes into a second keyslot from a file in memory (/run).
	tmp, err := os.CreateTemp(keyTmpDir, "orch-recovery-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.WriteString(recovery)
	if cerr := tmp.Close(); werr != nil || cerr != nil {
		return "", errors.Join(werr, cerr)
	}
	if !file {
		if _, err := diskRun(ctx, "", "wipefs", "-a", dev); err != nil {
			return "", err
		}
	}
	// The keys are 256 random bits, so a slow, memory-hungry key derivation would add nothing.
	format := append([]string{"luksFormat", "--batch-mode", "--type", "luks2", "--uuid", uuid, "--pbkdf", "pbkdf2"}, cipherArgs()...)
	if _, err := diskRun(ctx, key, "cryptsetup", append(format, "--key-file", "-", dev)...); err != nil {
		if !strings.Contains(strings.Join(format, " "), "adiantum") {
			return "", err
		}
		// A kernel without Adiantum still has AES, which is only slower on this CPU.
		format = append(format[:8:8], "--cipher", "aes-xts-plain64", "--key-size", "512")
		if _, err := diskRun(ctx, key, "cryptsetup", append(format, "--key-file", "-", dev)...); err != nil {
			return "", err
		}
	}
	// From here a failure leaves a disk nobody can use, so it is blanked again.
	fail := func(err error) (string, error) {
		diskRun(ctx, "", "cryptsetup", "close", mapperName(uuid))
		if !file {
			diskRun(ctx, "", "wipefs", "-a", dev)
		}
		setImmutable(ctx, mp, false)
		return "", err
	}
	if _, err := diskRun(ctx, key, "cryptsetup", "luksAddKey", "--batch-mode", "--pbkdf", "pbkdf2", "--key-file", "-", dev, tmp.Name()); err != nil {
		return fail(err)
	}
	if _, err := diskRun(ctx, key, "cryptsetup", "open", "--type", "luks2", "--key-file", "-", dev, mapperName(uuid)); err != nil {
		return fail(err)
	}
	if _, err := diskRun(ctx, "", "mkfs.ext4", "-F", "-q", "/dev/mapper/"+mapperName(uuid)); err != nil {
		return fail(err)
	}
	setImmutable(ctx, mp, true)
	if _, err := diskRun(ctx, "", "mount", "-t", "ext4", "/dev/mapper/"+mapperName(uuid), mp); err != nil {
		return fail(err)
	}
	if err := saveEncrypted(append(records, record)); err != nil {
		diskRun(ctx, "", "umount", mp)
		return fail(err)
	}
	done = true
	if file {
		return fmt.Sprintf("Created a %d GB encrypted volume at %s", gb, mp), nil
	}
	return fmt.Sprintf("Encrypted %s and mounted it at %s", dev, mp), nil
}

func (a *Agent) diskUnlock(ctx context.Context, args map[string]string) (string, error) {
	uuid, key := args["uuid"], args["disk_key"]
	records := loadEncrypted()
	for i, r := range records {
		if r.UUID != uuid {
			continue
		}
		if key == "" {
			return "", errors.New("the server has no key for this disk")
		}
		if !isMountpoint(r.Mountpoint) {
			if err := openAndMount(ctx, cmp.Or(r.File, "UUID="+uuid), uuid, key, r.Mountpoint); err != nil {
				return "", err
			}
		}
		records[i].Off = false
		if err := saveEncrypted(records); err != nil {
			return "", err
		}
		msg := "Unlocked " + r.Mountpoint
		if started, err := a.restartUnder(ctx, r.Mountpoint); err != nil {
			return msg, fmt.Errorf("unlocked, but could not restart the containers that use it: %w", err)
		} else if len(started) > 0 {
			msg += " and started " + strings.Join(started, ", ")
		}
		return msg, nil
	}
	return "", errors.New("this device has no encrypted disk with that ID")
}

// diskDelete locks an encrypted disk and destroys it: a container file is deleted, a disk or
// partition is wiped so it can be used again.
func (a *Agent) diskDelete(ctx context.Context, mp, confirm string) (string, error) {
	if confirm != mp {
		return "", errors.New("not confirmed: the confirmation must equal the folder")
	}
	for _, r := range loadEncrypted() {
		if r.Mountpoint != mp {
			continue
		}
		if _, _, err := a.diskLock(ctx, mp); err != nil {
			return "", err
		}
		if r.File == "" {
			if _, err := diskRun(ctx, "", "wipefs", "-a", "/dev/disk/by-uuid/"+r.UUID); err != nil {
				return "", err
			}
		} else if err := os.Remove(r.File); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		var keep []encryptedRecord
		for _, o := range loadEncrypted() {
			if o.UUID != r.UUID {
				keep = append(keep, o)
			}
		}
		setImmutable(ctx, mp, false)
		os.Remove(mp)
		return "Erased the encrypted volume at " + mp, saveEncrypted(keep)
	}
	return "", fmt.Errorf("%s is not an encrypted volume", mp)
}

// diskLock unmounts and closes the encrypted disk at mp. ok is false when mp is not one.
func (a *Agent) diskLock(ctx context.Context, mp string) (msg string, ok bool, err error) {
	records := loadEncrypted()
	for i, r := range records {
		if r.Mountpoint != mp {
			continue
		}
		users, err := a.containersUnder(ctx, mp)
		if err != nil {
			return "", true, err
		}
		for _, c := range users {
			if c.State.Running {
				return "", true, fmt.Errorf("%s is using this disk; stop it first", strings.TrimPrefix(c.Name, "/"))
			}
		}
		if isMountpoint(mp) {
			if _, err := diskRun(ctx, "", "umount", mp); err != nil {
				return "", true, err
			}
		}
		if _, err := os.Stat("/dev/mapper/" + mapperName(r.UUID)); err == nil {
			if _, err := diskRun(ctx, "", "cryptsetup", "close", mapperName(r.UUID)); err != nil {
				return "", true, err
			}
		}
		records[i].Off = true
		return "Locked " + mp, true, saveEncrypted(records)
	}
	return "", false, nil
}

type mountUser struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	State struct {
		Running bool   `json:"Running"`
		Error   string `json:"Error"`
	} `json:"State"`
	Mounts []struct {
		Source string `json:"Source"`
	} `json:"Mounts"`
}

// containersUnder lists the containers that mount mp or a folder inside it.
func (a *Agent) containersUnder(ctx context.Context, mp string) ([]mountUser, error) {
	if a.docker == nil {
		return nil, nil
	}
	var list []struct {
		ID string `json:"Id"`
	}
	if err := a.docker.call(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}}, nil, &list); err != nil {
		return nil, err
	}
	var out []mountUser
	for _, l := range list {
		var c mountUser
		if err := a.docker.call(ctx, http.MethodGet, "/containers/"+l.ID+"/json", nil, nil, &c); err != nil {
			return nil, err
		}
		for _, m := range c.Mounts {
			if api.PathUnder(m.Source, mp) {
				out = append(out, c)
				break
			}
		}
	}
	return out, nil
}

// restartUnder brings back the containers that need the disk: running ones are restarted so they
// see it, and ones Docker could not start while it was locked are started. Containers that were
// stopped on purpose have no start error and are left alone.
func (a *Agent) restartUnder(ctx context.Context, mp string) ([]string, error) {
	users, err := a.containersUnder(ctx, mp)
	if err != nil {
		return nil, err
	}
	var done []string
	var errs []error
	for _, c := range users {
		switch {
		case c.State.Running:
			err = a.docker.Restart(ctx, c.ID)
		case c.State.Error != "":
			err = a.docker.Start(ctx, c.ID)
		default:
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		done = append(done, strings.TrimPrefix(c.Name, "/"))
	}
	return done, errors.Join(errs...)
}
