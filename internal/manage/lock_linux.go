package manage

import (
	"fmt"
	"os"
)

func lockPath(name string) (string, error) {
	return fmt.Sprintf("/run/user/%d/mazu-%s.lock", os.Getuid(), name), nil
}
