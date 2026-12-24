package media

import "os"

// Location returns what tells the directory path from any other later, or "" if nothing does.
func Location(path string) (string, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return rootLocation(root)
}

func rootLocation(root *os.Root) (string, error) {
	found, _, err := locate(root)
	return found, err
}

func locate(root *os.Root) (string, mount, error) {
	directory, err := root.Open(".")
	if err != nil {
		return "", mount{}, err
	}
	defer directory.Close()
	return location(directory)
}
