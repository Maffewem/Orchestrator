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
	stealth bool                // we switched stealth mode on
	worked  map[string][]string // the spelling that worked for each change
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

// column reads one column of `bladectl get status`, a box-drawn table with a header row and one row for
// the blade: "│ BLADE │ ... │ STEALTH MODE │ IDENTIFY │ ...". It returns "" when the column is missing.
func statusColumn(out, name string) string {
	var header, row []string
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, "│") {
			continue
		}
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "│"), "│")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if header == nil {
			header = cells
		} else if row == nil {
			row = cells
		}
	}
	for i, h := range header {
		if strings.EqualFold(h, name) && i < len(row) {
			return row[i]
		}
	}
	return ""
}

// state reads the IDENTIFY or STEALTH MODE column, lower-cased.
func (b *bladectlLEDs) state(bin, column string) (string, bool) {
	out, err := b.run(bin, "get", "status")
	if err != nil {
		return "", false
	}
	v := strings.ToLower(statusColumn(out, column))
	return v, v != ""
}

func isOn(v string) bool {
	switch v {
	case "active", "on", "enabled", "yes", "true":
		return true
	}
	return false
}

// bladectl 0.11.5 has no --clear: `set identify --confirm` is what ends identify (never --wait, which blocks
// until a button is pressed). Other versions spell the "off" and "on" forms differently, and some have no flag for them at all, so
// each change tries the known spellings in turn and checks the result in `get status` after each.
var (
	identifyOffForms = [][]string{{"set", "identify", "--confirm"}, {"set", "identify", "--clear"}, {"unset", "identify"}, {"clear", "identify"}, {"set", "identify", "off"}, {"set", "identify", "--off"}, {"set", "identify", "--disable"}}
	stealthOnForms   = [][]string{{"set", "stealth", "--enable"}, {"set", "stealth", "on"}, {"set", "stealth", "--on"}, {"set", "stealth", "true"}, {"set", "stealth"}}
	stealthOffForms  = [][]string{{"set", "stealth", "--disable"}, {"set", "stealth", "off"}, {"unset", "stealth"}, {"set", "stealth", "--off"}, {"set", "stealth", "false"}, {"set", "stealth", "--clear"}}
)

// change makes one column reach the wanted state: nothing is run when it is already there, and each
// spelling is tried until the status shows it. The spelling that worked is remembered.
func (b *bladectlLEDs) change(bin, column string, wantOn bool, forms [][]string) error {
	if v, ok := b.state(bin, column); ok && isOn(v) == wantOn {
		return nil
	}
	if b.worked == nil {
		b.worked = map[string][]string{}
	}
	key := column
	if wantOn {
		key += "+"
	}
	try := forms
	if w := b.worked[key]; w != nil {
		try = append([][]string{w}, forms...)
	}
	var last error
	for _, f := range try {
		out, err := b.run(bin, f...)
		if err != nil {
			last = fmt.Errorf("bladectl %s: %v: %s", strings.Join(f, " "), err, strings.TrimSpace(out))
			continue
		}
		v, ok := b.state(bin, column)
		if !ok || isOn(v) == wantOn {
			// Without a readable status the command is taken at its word.
			b.worked[key] = f
			return nil
		}
		last = fmt.Errorf("bladectl %s ran but %s is still %s", strings.Join(f, " "), column, v)
	}
	if last == nil {
		last = errors.New("no bladectl command changed " + column)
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
			if err := b.change(bin, "STEALTH MODE", false, stealthOffForms); err == nil {
				b.stealth = false
			}
		}
		if out, err := b.run(bin, "set", "identify"); err != nil {
			return fmt.Errorf("bladectl set identify: %v: %s", err, strings.TrimSpace(out))
		}
		return nil
	case "off", "stealth":
		b.change(bin, "IDENTIFY", false, identifyOffForms)
		if err := b.change(bin, "STEALTH MODE", true, stealthOnForms); err != nil {
			return err
		}
		b.stealth = true
		return nil
	case "restore":
		identErr := b.change(bin, "IDENTIFY", false, identifyOffForms)
		if b.stealth {
			if err := b.change(bin, "STEALTH MODE", false, stealthOffForms); err != nil {
				return err
			}
			b.stealth = false
		}
		return identErr
	}
	return errors.New(bladeCM4Note)
}

func (b *bladectlLEDs) Restore() { b.Set(bladeCM4LEDName, "restore") }
