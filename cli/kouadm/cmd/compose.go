package cmd

import (
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/core/devices"
)

//go:embed compose.yaml
var composeFile []byte

//go:embed compose.openbao.yaml
var openBaoOverride []byte

//go:embed openbao.hcl
var openBaoConfig []byte

const (
	composeName   = "compose.yaml"
	overrideName  = "compose.override.yaml"
	openBaoName   = "openbao.hcl"
	envName       = ".env"
	secretsDir    = "secrets"
	storageDir    = "storage"
	adminPort     = "3102"
	passwordBytes = 32
	nextSteps     = `Compose project for Kourou %[1]s written to %[2]s, operator profile %[3]s added.
Next:
  cd %[2]s
  sudo chown -R 65532:65532 secrets storage
%[5]s  kouadm compose up .
  kouadm %[4]soperators link %[3]s
  kouadm %[4]s--profile %[3]s organizations list
`
	fillBucket      = "  edit .env: set S3_ENDPOINT, S3_BUCKET and the S3 access keys\n"
	setUpOpenBao    = "  set up OpenBao with the guide Encrypt a Compose install with OpenBao\n"
	openBaoSettings = `API_MASTER_KEY_DRIVER=transit
API_MASTER_KEY_URL=http://openbao:8200/v1/transit
API_MASTER_KEY_NAME=kourou
DEVICES_MASTER_KEY_DRIVER=transit
DEVICES_MASTER_KEY_URL=http://openbao:8200/v1/transit
DEVICES_MASTER_KEY_NAME=kourou
`
)

var (
	databasePasswords = []string{"POSTGRES_PASSWORD", "API_DB_PASSWORD", "DEVICES_DB_PASSWORD", "ADMIN_DB_PASSWORD"}
	bucketSettings    = []string{"S3_ENDPOINT", "S3_REGION", "S3_BUCKET", "API_S3_ACCESS_KEY_ID", "API_S3_SECRET_ACCESS_KEY", "DEVICES_S3_ACCESS_KEY_ID", "DEVICES_S3_SECRET_ACCESS_KEY", "ADMIN_S3_ACCESS_KEY_ID", "ADMIN_S3_SECRET_ACCESS_KEY"}
)

type composeFlags struct {
	caDir      string
	withCA     bool
	devicesURL string
	adminHosts []string
	operator   string
	version    string
	storage    string
	openBao    bool
	yes        bool
}

func composeCommand(s *session) *cobra.Command {
	command := leaf(s, "init <dir> --ca <ca_dir> [--with-ca] [--devices-url <url>] [--admin-host <host>]... [--operator <name>] [--version <tag>] [--storage fs|s3] [--with-openbao]", "Write a Docker Compose project for one host into <dir>, with its passwords, link keys and admin server certificate, and add the operator profile", initCompose, cmdline.ExactArgs("dir"))
	flags := command.Flags()
	flags.StringVar(&s.compose.caDir, "ca", "", "The directory holding ca.pem and ca.key, from certs ca")
	flags.BoolVar(&s.compose.withCA, "with-ca", false, "Issue a new CA into the --ca directory first, as certs ca does")
	flags.StringVar(&s.compose.devicesURL, "devices-url", "http://localhost:3101", "The public URL devices download from")
	flags.StringArrayVar(&s.compose.adminHosts, "admin-host", []string{"localhost"}, "A DNS name or IP address on the admin server certificate, repeatable, the first one in the profile URL")
	flags.StringVar(&s.compose.operator, "operator", "admin", "The operator profile to add to the home, registered later by operators link")
	flags.StringVar(&s.compose.version, "version", "", "The release tag the images use, kouadm's own release by default")
	flags.StringVar(&s.compose.storage, "storage", "fs", "Where builds are stored: fs for the project's storage folder, s3 for a bucket set in .env")
	flags.BoolVar(&s.compose.openBao, "with-openbao", false, "Add an OpenBao service that holds the master key encrypting builds, to initialize before the first start, for Kourou v0.2.0-rc.3 or later")
	_ = command.MarkFlagRequired("ca")
	return cmdline.Group("compose", "Write, start, stop, update, back up or restore a Docker Compose project for one host", command,
		upCommand(s),
		downCommand(s),
		updateCommand(s),
		backupCommand(s),
		restoreCommand(s),
		leaf(s, "file", "Print the Compose file of this kouadm's release", printComposeFile, cmdline.ExactArgs()),
	)
}

func postgresExec(tool string, args ...string) []string {
	return append([]string{"exec", "-T", "postgres", tool, "-U", "kourou", "-d", "kourou"}, args...)
}

func (s session) dockerCompose(ctx context.Context, dir string, stdin io.Reader, stdout io.Writer, args ...string) error {
	return s.run(ctx, nil, "docker", composeArgs(dir, args...), stdin, stdout, s.stderr)
}

func composeArgs(dir string, args ...string) []string {
	return append([]string{"compose", "--project-directory", dir}, args...)
}

func printComposeFile(_ context.Context, s session, _ []string) error {
	_, err := s.stdout.Write(composeFile)
	return err
}

func initCompose(_ context.Context, s session, args []string) error {
	dir, f := args[0], s.compose
	tag, err := imageVersion(f.version)
	if err != nil {
		return err
	}
	home, absent, err := checkCompose(s.home, dir, f)
	if err != nil {
		return err
	}
	ca, err := composeCA(f)
	if err != nil {
		return err
	}
	if err := writeProject(home, dir, absent, ca, tag, f); err != nil {
		if f.withCA {
			return fmt.Errorf("%w; the new CA in %s stays, pass --ca %[2]s without --with-ca to reuse it", err, f.caDir)
		}
		return err
	}
	beforeUp := ""
	if f.storage == "s3" {
		beforeUp = fillBucket
	}
	if f.openBao {
		beforeUp += setUpOpenBao
	}
	_, err = fmt.Fprintf(s.stdout, nextSteps, tag, dir, f.operator, homeFlag(s.home), beforeUp)
	return err
}

func checkCompose(home, dir string, f composeFlags) (string, bool, error) {
	if f.caDir == "" {
		return "", false, errors.New("--ca: empty")
	}
	if err := checkCAOutside(f.caDir, dir); err != nil {
		return "", false, err
	}
	if err := checkDevicesURL(f.devicesURL); err != nil {
		return "", false, err
	}
	if f.storage != "fs" && f.storage != "s3" {
		return "", false, fmt.Errorf("--storage %q is unknown: use fs or s3", f.storage)
	}
	if slices.Contains(f.adminHosts, "") {
		return "", false, errors.New("--admin-host: empty")
	}
	home, err := checkNewProfile(home, f.operator, profileURL(f.adminHosts))
	if err != nil {
		return "", false, err
	}
	absent, err := emptyDir(dir)
	return home, absent, err
}

func checkDevicesURL(raw string) error {
	if strings.Contains(raw, "$") {
		return fmt.Errorf("--devices-url %q holds a $, which Compose would read as a variable", raw)
	}
	if _, err := devices.ParseURL(raw); err != nil {
		return fmt.Errorf("--devices-url %q is %w", raw, err)
	}
	return nil
}

func checkCAOutside(caDir, dir string) error {
	ca, err := filepath.Abs(caDir)
	if err != nil {
		return err
	}
	project, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(project, ca); err == nil && filepath.IsLocal(rel) {
		return fmt.Errorf("--ca %s is inside %s, keep the CA out of the project", caDir, dir)
	}
	return nil
}

func profileURL(adminHosts []string) string {
	return "https://" + net.JoinHostPort(adminHosts[0], adminPort)
}

func emptyDir(dir string) (absent bool, err error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s is not an empty directory: %w", dir, err)
	}
	if len(entries) > 0 {
		return false, fmt.Errorf("%s is not an empty directory", dir)
	}
	return false, nil
}

func composeCA(f composeFlags) (issuer, error) {
	if f.withCA {
		if err := writeNewCA(f.caDir); err != nil {
			return issuer{}, err
		}
	}
	return loadIssuer(f.caDir)
}

func writeProject(home, dir string, absent bool, ca issuer, tag string, f composeFlags) error {
	files, err := projectFiles(dir, ca, tag, f)
	if err != nil {
		return err
	}
	if absent {
		if err := os.Mkdir(dir, 0o755); err != nil {
			return err
		}
	}
	err = os.Mkdir(filepath.Join(dir, secretsDir), 0o700)
	if err == nil {
		err = os.Mkdir(filepath.Join(dir, storageDir), 0o700)
	}
	if err == nil {
		err = cmdline.WriteAllNew(files...)
	}
	if err == nil && f.openBao {
		// OpenBao runs as another user than the operator, whose umask can keep the file private.
		err = os.Chmod(filepath.Join(dir, openBaoName), 0o644)
	}
	if err == nil {
		err = addProfile(home, &ca, f.operator, profileURL(f.adminHosts))
	}
	if err != nil {
		return errors.Join(err, removeProject(dir, absent))
	}
	return nil
}

func projectFiles(dir string, ca issuer, tag string, f composeFlags) ([]cmdline.NewFile, error) {
	linkKey, linkPub, err := newLinkKeys()
	if err != nil {
		return nil, err
	}
	server, key, err := serverCertificate(&ca, f.adminHosts, defaultDays)
	if err != nil {
		return nil, err
	}
	secrets := filepath.Join(dir, secretsDir)
	files := []cmdline.NewFile{
		{Path: filepath.Join(dir, composeName), Data: composeFile},
		{Path: filepath.Join(dir, envName), Data: envFile(tag, f), Private: true},
		{Path: filepath.Join(secrets, linkSigningKey), Data: linkKey, Private: true},
		{Path: filepath.Join(secrets, linkPublicKey), Data: linkPub},
		{Path: filepath.Join(secrets, serverKey), Data: key, Private: true},
		{Path: filepath.Join(secrets, serverCert), Data: server},
		{Path: filepath.Join(secrets, caCert), Data: ca.pem},
	}
	if f.openBao {
		files = append(files,
			cmdline.NewFile{Path: filepath.Join(dir, overrideName), Data: openBaoOverride},
			cmdline.NewFile{Path: filepath.Join(dir, openBaoName), Data: openBaoConfig})
	}
	return files, nil
}

func envFile(tag string, f composeFlags) []byte {
	var env strings.Builder
	fmt.Fprintf(&env, "KOUROU_VERSION=%s\nDEVICES_URL=%s\n", tag, f.devicesURL)
	for _, name := range databasePasswords {
		password := make([]byte, passwordBytes)
		_, _ = rand.Read(password)
		fmt.Fprintf(&env, "%s=%x\n", name, password)
	}
	if f.storage == "s3" {
		env.WriteString("STORAGE_DRIVER=s3\n")
		for _, name := range bucketSettings {
			fmt.Fprintf(&env, "%s=\n", name)
		}
	}
	if f.openBao {
		env.WriteString(openBaoSettings)
	}
	return []byte(env.String())
}

func removeProject(dir string, absent bool) error {
	if absent {
		return os.RemoveAll(dir)
	}
	var err error
	for _, name := range []string{composeName, overrideName, openBaoName, envName, secretsDir, storageDir} {
		err = errors.Join(err, os.RemoveAll(filepath.Join(dir, name)))
	}
	return err
}
