package launcher

import (
	"fmt"
	"os/exec"
	"strings"
)

// StartDetached reports startup errors synchronously. The child owns its
// lifetime; reap it without waiting for the GUI to close on the UI thread.
func StartDetached(p Proc) error {
	cmd := exec.Command(p.Name, p.Args...)
	cmd.Dir = p.Dir
	detach(cmd)
	// The macOS helper exits after handing off to the app, not when the app closes.
	if p.Name == "open" && len(p.Args) > 0 && (p.Args[0] == "-na" || p.Args[0] == "-a" || strings.HasPrefix(p.Args[0], "warp://")) {
		_, err := cmd.Output()
		if exit, ok := err.(*exec.ExitError); ok {
			if reason := strings.TrimSpace(string(exit.Stderr)); reason != "" {
				return fmt.Errorf("%s: %w", reason, err)
			}
			return fmt.Errorf("open: %w", err)
		}
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
