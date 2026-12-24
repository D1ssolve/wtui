package launcher

import "os/exec"

// StartDetached reports startup errors synchronously. The child owns its
// lifetime; reap it without waiting for the GUI to close on the UI thread.
func StartDetached(p Proc) error {
	cmd := exec.Command(p.Name, p.Args...)
	cmd.Dir = p.Dir
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
