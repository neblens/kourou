package cmdline

import (
	"errors"
	"io/fs"
	"os"
)

type NewFile struct {
	Path    string
	Data    []byte
	Private bool
}

func WriteAllNew(files ...NewFile) error {
	for i, f := range files {
		if err := writeNew(f); err != nil {
			for _, written := range files[:i] {
				err = errors.Join(err, os.Remove(written.Path))
			}
			return err
		}
	}
	return nil
}

func writeNew(f NewFile) error {
	mode := fs.FileMode(0o644)
	if f.Private {
		mode = 0o600
	}
	file, err := os.OpenFile(f.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = file.Write(f.Data)
	if err = errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, os.Remove(f.Path))
	}
	return nil
}
