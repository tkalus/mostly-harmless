package httpunixagent

import (
	"context"
	"fmt"
)

func ExportTestPIDFileProcessRunning(path string) (bool, error) {
	return pidFileProcessRunning(path)
}

func ExportTestRemoveSocketIfStale(path string) error {
	return removeSocketIfStale(context.Background(), path)
}

func ExportTestClaimPIDFile(path string) error {
	file, err := claimPIDFile(path)
	if err != nil {
		return err
	}

	err = file.Close()
	if err != nil {
		return fmt.Errorf("close pidfile: %w", err)
	}

	return nil
}
