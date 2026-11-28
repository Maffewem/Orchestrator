package agent

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/Maffewem/Orchestrator/internal/api"
)

// Compute Blade LEDs on a CM4. There is no RP1 chip, so the agent cannot drive the two LEDs itself; the
// Compute Blade agent (installed from the Thermal tab) owns them and bladectl can ask it for its identify
// LED and for stealth mode. There is no per-colour command, so this profile offers only Identify and
// Lights off: no colours, no brightness and no warning rules.

const bladeCM4Note = "On a Compute Blade with a CM4, Identify and Lights off work through the Compute Blade agent. Colours and warnings are not available."

const bladeCtlMissingNote = "The Compute Blade agent (bladectl) is not installed on this device. Install it from the Thermal tab to get Identify and Lights off here."

var bladeCM4LEDName = "blade-identity"

type bladectlLEDs struct {
	// lookup finds bladectl (empty when it is not installed); run runs it.
	lookup func() string
	run    func(bin string, args ...string) (string, error)

	mu      sync.Mutex
	stealth bool // we switched stealth mode on
}

func newBladectlLEDs() ledDriver {
	return &bladectlLEDs{
		lookup: func() string {
			if p, err := exec.LookPath("bladectl"); err == nil {
				return p
			}
			if _, err := os.Stat("/usr/bin/bladectl"); err == nil {
				return "/usr/bin/bladectl"
			}
			return ""
		},
		run: bladectlOutput,
	}
}

func (b *bladectlLEDs) List() ([]api.LED, string, error) {
	if b.lookup() == "" {
		return nil, bladeCtlMissingNote, nil
	}
	return []api.LED{{Name: bladeCM4LEDName, Role: "status", Max: 1}}, "", nil
}

// stealthSet turns stealth mode on or off. The flag spelling differs between bladectl versions, so
// the common forms are tried in turn and the last error is reported.
func (b *bladectlLEDs) stealthSet(bin string, on bool) error {
	forms := [][]string{{"set", "stealth", "--enable"}, {"set", "stealth", "on"}}
	if !on {
		forms = [][]string{{"set", "stealth", "--disable"}, {"set", "stealth", "off"}}
	}
	var last error
	for _, f := range forms {
		out, err := b.run(bin, f...)
		if err == nil {
			return nil
		}
		last = fmt.Errorf("bladectl %s: %v: %s", strings.Join(f, " "), err, strings.TrimSpace(out))
	}
	return last
}

func (b *bladectlLEDs) Set(name, pattern string) error {
	if name != bladeCM4LEDName {
		return fmt.Errorf("no blade LED called %q (use %s)", name, bladeCM4LEDName)
	}
	bin := b.lookup()
	if bin == "" {
		return errors.New(bladeCtlMissingNote)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch pattern {
	case "identify":
		// Identify must be visible even while Lights off is on; it is put back afterwards.
		if b.stealth {
			if err := b.stealthSet(bin, false); err == nil {
				b.stealth = false
			}
		}
		if out, err := b.run(bin, "set", "identify"); err != nil {
			return fmt.Errorf("bladectl set identify: %v: %s", err, strings.TrimSpace(out))
		}
		return nil
	case "off", "stealth":
		b.run(bin, "set", "identify", "--clear")
		if err := b.stealthSet(bin, true); err != nil {
			return err
		}
		b.stealth = true
		return nil
	case "restore":
		b.run(bin, "set", "identify", "--clear")
		if b.stealth {
			if err := b.stealthSet(bin, false); err != nil {
				return err
			}
			b.stealth = false
		}
		return nil
	}
	return errors.New(bladeCM4Note)
}

func (b *bladectlLEDs) Restore() { b.Set(bladeCM4LEDName, "restore") }
