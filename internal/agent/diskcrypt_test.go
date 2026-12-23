//go:build linux

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTools replaces the disk tools and paths, and records every command run.
func fakeTools(t *testing.T, fail func(cmd string) bool) *[]string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	for _, n := range []string{"cryptsetup", "mkfs.ext4"} {
		os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755)
	}
	t.Setenv("PATH", bin)
	run, image, keys, rec, free, cpu := diskRun, imageDir, keyTmpDir, encryptedPath, freeBytes, cpuinfo
	t.Cleanup(func() {
		diskRun, imageDir, keyTmpDir, encryptedPath, freeBytes, cpuinfo = run, image, keys, rec, free, cpu
	})
	imageDir, keyTmpDir, encryptedPath = filepath.Join(dir, "img"), dir, filepath.Join(dir, "encrypted.json")
	cpuinfo = filepath.Join(dir, "cpuinfo")
	os.WriteFile(cpuinfo, []byte("Features\t: fp asimd\n"), 0o644)
	freeBytes = func(string) int64 { return 20 << 30 }
	var ran []string
	diskRun = func(_ context.Context, _ string, name string, args ...string) (string, error) {
		cmd := name + " " + strings.Join(args, " ")
		ran = append(ran, cmd)
		if name == "fallocate" {
			os.WriteFile(args[len(args)-1], nil, 0o600)
		}
		if fail != nil && fail(cmd) {
			return "", errors.New("failed: " + cmd)
		}
		return "", nil
	}
	return &ran
}

func volumeArgs(t *testing.T) map[string]string {
	return map[string]string{"uuid": "11111111-2222-4333-8444-555555555555", "mountpoint": filepath.Join(t.TempDir(), "private"),
		"size_gb": "8", "disk_key": "k", "disk_recovery": "r"}
}

func TestEncryptedVolumeFileLifecycle(t *testing.T) {
	ran := fakeTools(t, nil)
	args := volumeArgs(t)
	a := &Agent{}
	if _, err := diskEncrypt(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(*ran, "\n")
	if strings.Contains(all, "wipefs") {
		t.Error("making a volume file must not wipe anything")
	}
	if !strings.Contains(all, "adiantum") {
		t.Error("a CPU without AES should use Adiantum")
	}
	got := encryptedMounts(func(string) bool { return true })
	if len(got) != 1 || !got[0].File || got[0].SizeGB != 8 || !got[0].Unlocked {
		t.Fatalf("report: %+v", got)
	}
	mp := args["mountpoint"]
	if _, ok, err := a.diskLock(context.Background(), mp); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := encryptedMounts(func(string) bool { return false }); !got[0].Off {
		t.Error("a locked volume must stay locked")
	}
	if _, err := a.diskDelete(context.Background(), mp, "nope"); err == nil {
		t.Error("delete needs the folder typed back")
	}
	if _, err := a.diskDelete(context.Background(), mp, mp); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(imageDir, "*")); len(left) != 0 || len(loadEncrypted()) != 0 {
		t.Error("the file and record should be gone", left)
	}
}

func TestEncryptFailureLeavesNothingBehind(t *testing.T) {
	fakeTools(t, func(cmd string) bool { return strings.HasPrefix(cmd, "mkfs.ext4") })
	if _, err := diskEncrypt(context.Background(), volumeArgs(t)); err == nil {
		t.Fatal("expected an error")
	}
	if left, _ := filepath.Glob(filepath.Join(imageDir, "*")); len(left) != 0 || len(loadEncrypted()) != 0 {
		t.Error("a failed volume left files behind", left)
	}
}

func TestEncryptKeepsRoomAndFallsBackToAES(t *testing.T) {
	ran := fakeTools(t, func(cmd string) bool { return strings.Contains(cmd, "adiantum") })
	args := volumeArgs(t)
	args["size_gb"] = "19"
	if _, err := diskEncrypt(context.Background(), args); err == nil || !strings.Contains(err.Error(), "not enough room") {
		t.Fatal(err)
	}
	args["size_gb"] = "4"
	if _, err := diskEncrypt(context.Background(), args); err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(*ran, "\n"); !strings.Contains(all, "--pbkdf pbkdf2 --cipher aes-xts-plain64 --key-size 512 --key-file -") {
		t.Error(all)
	}
}

func TestEraseEncryptedDiskWipesIt(t *testing.T) {
	ran := fakeTools(t, nil)
	mp := filepath.Join(t.TempDir(), "ssd")
	if err := saveEncrypted([]encryptedRecord{{UUID: "11111111-2222-4333-8444-555555555555", Mountpoint: mp}}); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Agent{}).diskDelete(context.Background(), mp, mp); err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(*ran, "\n"); !strings.Contains(all, "wipefs -a /dev/disk/by-uuid/11111111-") || len(loadEncrypted()) != 0 {
		t.Error(all)
	}
}
