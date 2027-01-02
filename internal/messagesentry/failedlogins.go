package messagesentry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/matthewCudby22896/message-sentry/internal/common"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
)

// maxFailedLogins is how many times in a row an app can fail to sign in before it's disabled, as
// repeated failures can get the user's account locked.
const maxFailedLogins = 2

// failedLoginsPath returns the path of the file that counts an app's failed logins in a row. It's a
// file so that it's kept between runs, even if the database is deleted.
func failedLoginsPath(app types.App) string {
	return filepath.Join(common.ProgramDirectory(), fmt.Sprintf("%s-failed-logins", app))
}

func getFailedLogins(app types.App) (int, error) {
	data, err := os.ReadFile(failedLoginsPath(app))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("reading failed logins: %w", err)
	}
	count, err := strconv.Atoi(string(data))
	if err != nil {
		return 0, fmt.Errorf("parsing failed logins: %w", err)
	}
	return count, nil
}

func incrementFailedLogins(app types.App) error {
	count, err := getFailedLogins(app)
	if err != nil {
		return err
	}
	ownerOnlyAccess := os.FileMode(0o600)
	if err := os.WriteFile(failedLoginsPath(app), []byte(strconv.Itoa(count+1)), ownerOnlyAccess); err != nil {
		return fmt.Errorf("writing failed logins: %w", err)
	}
	return nil
}

func clearFailedLogins(app types.App) error {
	if err := os.Remove(failedLoginsPath(app)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("clearing failed logins: %w", err)
	}
	return nil
}
