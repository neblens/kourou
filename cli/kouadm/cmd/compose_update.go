package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	versionKey   = "KOUROU_VERSION="
	updatedSteps = `Compose project %[1]s updated to Kourou %[2]s.
Next:
  cd %[1]s
  kouadm compose down .
  kouadm compose up .
`
	setUpNext = "    from a terminal, since it sets OpenBao up and shows its two keys once\n"
)

var requiredVariable = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*):\?`)

type rewrite struct {
	path string
	info fs.FileInfo
	data []byte
}

func updateCommand(s *session) *cobra.Command {
	command := leaf(s, "update <dir> [--version <tag>]", "Rewrite the Compose file of a project from compose init with this kouadm's release, and set its version in .env", updateCompose, cmdline.ExactArgs("dir"))
	command.Flags().StringVar(&s.compose.version, "version", "", "The release tag the images use, kouadm's own release by default")
	return command
}

func updateCompose(_ context.Context, s session, args []string) error {
	dir := args[0]
	tag, err := imageVersion(s.compose.version)
	if err != nil {
		return err
	}
	composeInfo, err := installFile(dir, composeName)
	if err != nil {
		return err
	}
	envInfo, err := installFile(dir, envName)
	if err != nil {
		return err
	}
	composePath, envPath := filepath.Join(dir, composeName), filepath.Join(dir, envName)
	oldCompose, err := os.ReadFile(composePath)
	if err != nil {
		return err
	}
	env, err := os.ReadFile(envPath)
	if err != nil {
		return err
	}
	if missing := missingVariables(env); len(missing) > 0 {
		return fmt.Errorf("%s lacks %s, which this release's Compose file requires", envPath, strings.Join(missing, ", "))
	}
	if err := rewritePair(rewrite{composePath, composeInfo, composeFile}, rewrite{envPath, envInfo, withSetting(env, versionKey+tag)}, oldCompose); err != nil {
		return err
	}
	steps := updatedSteps
	if !setsKeyService(func(_, variable string) string { return envValue(env, variable) }) {
		steps += setUpNext
	}
	_, err = fmt.Fprintf(s.stdout, steps, dir, tag)
	return err
}

func checkInstall(dir string) error {
	for _, name := range []string{composeName, envName} {
		if _, err := installFile(dir, name); err != nil {
			return err
		}
	}
	return nil
}

func installFile(dir, name string) (fs.FileInfo, error) {
	info, err := os.Lstat(filepath.Join(dir, name))
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", name)
	}
	if err != nil {
		return nil, fmt.Errorf("%s is not a Compose install from kouadm compose init: %w", dir, err)
	}
	return info, nil
}

func missingVariables(env []byte) []string {
	known := map[string]bool{strings.TrimSuffix(versionKey, "="): true}
	for line := range strings.Lines(string(env)) {
		if name, _, ok := strings.Cut(line, "="); ok {
			known[name] = true
		}
	}
	var missing []string
	for _, match := range requiredVariable.FindAllStringSubmatch(string(composeFile), -1) {
		if name := match[1]; !known[name] {
			known[name] = true
			missing = append(missing, name)
		}
	}
	return missing
}

func withSetting(env []byte, setting string) []byte {
	name, _, _ := strings.Cut(setting, "=")
	var out strings.Builder
	found := false
	for line := range strings.Lines(string(env)) {
		if strings.HasPrefix(line, name+"=") {
			found = true
			line = setting + line[len(strings.TrimRight(line, "\r\n")):]
		}
		out.WriteString(line)
	}
	if !found {
		if len(env) > 0 && !strings.HasSuffix(string(env), "\n") {
			out.WriteString("\n")
		}
		out.WriteString(setting)
		out.WriteString("\n")
	}
	return []byte(out.String())
}

func rewritePair(compose, env rewrite, oldCompose []byte) error {
	composeTemp, err := writeTemp(compose)
	if err != nil {
		return err
	}
	envTemp, err := writeTemp(env)
	if err != nil {
		return errors.Join(err, os.Remove(composeTemp))
	}
	if err := os.Rename(composeTemp, compose.path); err != nil {
		return errors.Join(err, os.Remove(composeTemp), os.Remove(envTemp))
	}
	if err := os.Rename(envTemp, env.path); err != nil {
		err = errors.Join(err, os.Remove(envTemp))
		if restoreErr := replaceFile(rewrite{compose.path, compose.info, oldCompose}); restoreErr != nil {
			return fmt.Errorf("%s and %s are half updated, rerun kouadm compose update: %w", compose.path, env.path, errors.Join(err, restoreErr))
		}
		return fmt.Errorf("%s not replaced, %s restored: %w", env.path, compose.path, err)
	}
	return nil
}

func replaceFile(r rewrite) error {
	temp, err := writeTemp(r)
	if err != nil {
		return err
	}
	if err := os.Rename(temp, r.path); err != nil {
		return errors.Join(err, os.Remove(temp))
	}
	return nil
}

func writeTemp(r rewrite) (string, error) {
	file, err := os.CreateTemp(filepath.Dir(r.path), "."+filepath.Base(r.path)+"-*")
	if err != nil {
		return "", err
	}
	owner := r.info.Sys().(*syscall.Stat_t)
	err = file.Chmod(r.info.Mode().Perm())
	if err == nil {
		if chownErr := file.Chown(int(owner.Uid), int(owner.Gid)); chownErr != nil {
			err = fmt.Errorf("%s is owned by %d:%d, which this user cannot keep, run the command as that owner: %w", r.path, owner.Uid, owner.Gid, chownErr)
		}
	}
	if err == nil {
		_, err = file.Write(r.data)
	}
	if err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return "", errors.Join(err, os.Remove(file.Name()))
	}
	return file.Name(), nil
}
