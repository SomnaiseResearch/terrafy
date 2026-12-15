// Package sandbox runs a local cloud emulator in Docker and applies
// Terraform against it, in a copy of the project, so configurations can be
// proven to deploy without touching a real account.
package sandbox

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Engine describes one emulator.
type Engine struct {
	Name    string
	Image   string
	Port    int
	Scheme  string
	Account string
	// Dockerfile builds the image locally when set (no published image).
	Dockerfile string
	// TokenEnv names an environment variable the engine needs.
	TokenEnv string
	Notes    string
}

// awsEmulatorDockerfile follows the AWS Emulator user guide ("Getting
// started with Docker"): AWS publishes RPM packages, not an image.
func awsEmulatorDockerfile() string {
	arch := "x86_64"
	if runtime.GOARCH == "arm64" {
		arch = "aarch64"
	}
	return `FROM public.ecr.aws/amazonlinux/amazonlinux:2023-minimal
ADD https://downloads.aws.com/aws-emulator/packages/aws-emulator/LTS/latest/aws-emulator-` + arch + `.rpm /tmp/aws-emulator.rpm
RUN rpm -i /tmp/aws-emulator.rpm && rm /tmp/aws-emulator.rpm \
    && mkdir -p /home/emulator && chown 1000 /home/emulator
USER 1000
ENV HOME=/home/emulator EMULATOR_BIND_ADDRESS=0.0.0.0 EMULATOR_TELEMETRY=off
ENTRYPOINT ["aws-emulator"]
`
}

// Engines are the supported emulators.
var Engines = map[string]Engine{
	"aws-emulator": {Name: "aws-emulator", Image: "terrafy/aws-emulator:latest", Port: 9297, Scheme: "https", Account: "000000000000",
		Notes: "official AWS Emulator (CC0); open Terraform gaps: aws_s3_bucket with hashicorp/aws >= 6.23.0 (issue 56), aws_security_group (issue 46)"},
	"moto":       {Name: "moto", Image: "motoserver/moto:latest", Port: 5000, Scheme: "http", Account: "123456789012", Notes: "moto server (Apache-2.0)"},
	"floci":      {Name: "floci", Image: "floci/floci:latest", Port: 4566, Scheme: "http", Account: "000000000000", Notes: "Floci (MIT), Terraform compatibility tests upstream"},
	"localstack": {Name: "localstack", Image: "localstack/localstack:latest", Port: 4566, Scheme: "http", Account: "000000000000", TokenEnv: "LOCALSTACK_AUTH_TOKEN", Notes: "LocalStack, needs an auth token since 2026"},
}

// EngineNames lists engines in preference order for "auto".
// EngineNames lists the engines; auto picks the first usable one. Floci
// comes first: it applied, verified and destroyed every AWS result of the
// evaluation, while the AWS Emulator cannot yet create S3 buckets with
// hashicorp/aws 6.23 or later.
var EngineNames = []string{"floci", "aws-emulator", "moto", "localstack"}

func init() {
	e := Engines["aws-emulator"]
	e.Dockerfile = awsEmulatorDockerfile()
	Engines["aws-emulator"] = e
}

// Instance is a running emulator.
type Instance struct {
	Engine    Engine
	Container string
	Port      int
	Endpoint  string
	// Files written by AWS Emulator (credentials, config, CA certificate).
	Dir string
}

// ContainerName returns the Docker container name of an engine.
func ContainerName(e Engine) string { return "terrafy-sandbox-" + e.Name }

func docker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("docker %s: %s", args[0], msg)
	}
	return out.String(), nil
}

// DockerAvailable reports whether the Docker daemon answers.
func DockerAvailable(ctx context.Context) bool {
	if _, err := exec.LookPath("docker"); err != nil {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_, err := docker(cctx, "info", "--format", "{{.ServerVersion}}")
	return err == nil
}

// Resolve picks an engine by name ("auto" or empty picks the first usable).
func Resolve(name string) (Engine, error) {
	if name == "" || name == "auto" {
		for _, n := range EngineNames {
			e := Engines[n]
			if e.TokenEnv != "" && os.Getenv(e.TokenEnv) == "" {
				continue
			}
			return e, nil
		}
	}
	e, ok := Engines[name]
	if !ok {
		return Engine{}, fmt.Errorf("unknown sandbox engine %q (use %s)", name, strings.Join(EngineNames, ", "))
	}
	if e.TokenEnv != "" && os.Getenv(e.TokenEnv) == "" {
		return Engine{}, fmt.Errorf("the %s engine needs %s", e.Name, e.TokenEnv)
	}
	return e, nil
}

// Status returns the running instance of an engine, if any.
func Status(ctx context.Context, e Engine) (*Instance, bool) {
	out, err := docker(ctx, "ps", "--filter", "name=^"+ContainerName(e)+"$", "--format", "{{.Names}}")
	if err != nil || strings.TrimSpace(out) == "" {
		return nil, false
	}
	return newInstance(e), true
}

func newInstance(e Engine) *Instance {
	inst := &Instance{Engine: e, Container: ContainerName(e), Port: e.Port, Endpoint: fmt.Sprintf("%s://127.0.0.1:%d", e.Scheme, e.Port)}
	if e.Name == "aws-emulator" {
		home, _ := os.UserHomeDir()
		inst.Dir = filepath.Join(home, ".aws", "emulator", fmt.Sprint(e.Port))
	}
	return inst
}

// Start ensures the image exists and starts the container; it waits until
// the emulator answers. progress receives human-readable status lines.
func Start(ctx context.Context, e Engine, progress func(string)) (*Instance, error) {
	if progress == nil {
		progress = func(string) {}
	}
	if !DockerAvailable(ctx) {
		return nil, errors.New("Docker is not running; the sandbox needs Docker")
	}
	if inst, ok := Status(ctx, e); ok {
		return inst, waitReady(ctx, inst)
	}
	if _, err := docker(ctx, "image", "inspect", e.Image); err != nil {
		if e.Dockerfile != "" {
			progress("Building the " + e.Name + " image (one time, downloads the AWS Emulator package)")
			dir, err := os.MkdirTemp("", "terrafy-emulator-build-")
			if err != nil {
				return nil, err
			}
			defer os.RemoveAll(dir)
			if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(e.Dockerfile), 0o644); err != nil {
				return nil, err
			}
			if _, err := docker(ctx, "build", "-t", e.Image, dir); err != nil {
				return nil, err
			}
		} else {
			progress("Pulling " + e.Image + " (one time)")
			if _, err := docker(ctx, "pull", e.Image); err != nil {
				return nil, err
			}
		}
	}
	args := []string{"run", "-d", "--rm", "--name", ContainerName(e), "--memory=2g", "--memory-swap=2g",
		"-p", fmt.Sprintf("127.0.0.1:%d:%d", e.Port, e.Port)}
	home, _ := os.UserHomeDir()
	switch e.Name {
	case "aws-emulator":
		dir := filepath.Join(home, ".aws", "emulator")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		args = append(args, "-e", "HOME="+home, "-v", dir+":"+dir)
		if runtime.GOOS == "linux" {
			args = append(args, "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()))
		}
		args = append(args, e.Image, "-p", fmt.Sprint(e.Port), "--telemetry", "off")
	case "localstack":
		// The name alone: docker takes the value from its environment, so
		// the token does not show in the process list.
		args = append(args, "-e", e.TokenEnv, e.Image)
	default:
		args = append(args, e.Image)
	}
	progress("Starting " + e.Name + " on 127.0.0.1:" + fmt.Sprint(e.Port))
	if _, err := docker(ctx, args...); err != nil {
		return nil, err
	}
	inst := newInstance(e)
	if err := waitReady(ctx, inst); err != nil {
		logs, _ := docker(ctx, "logs", "--tail", "30", inst.Container)
		return nil, fmt.Errorf("%v\n%s", err, logs)
	}
	return inst, nil
}

// Stop removes the container (the emulator keeps resources in memory, so
// they are gone afterwards).
func Stop(ctx context.Context, e Engine) error {
	_, err := docker(ctx, "rm", "-f", ContainerName(e))
	return err
}

func waitReady(ctx context.Context, inst *Instance) error {
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if ready(inst) {
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("%s did not become ready within 90 s", inst.Engine.Name)
}

func ready(inst *Instance) bool {
	if inst.Engine.Name == "aws-emulator" {
		pem, err := os.ReadFile(filepath.Join(inst.Dir, "ca.pem"))
		if err != nil {
			return false
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return false
		}
		client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
		res, err := client.Get(inst.Endpoint + "/__admin/health")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == 200
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", inst.Port), 2*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get(inst.Endpoint + "/")
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode < 500
}

// credentialVars are removed from the environment of sandbox commands so
// real credentials can never sign a request.
var credentialVars = []string{
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN", "AWS_PROFILE", "AWS_DEFAULT_PROFILE",
	"AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ROLE_SESSION_NAME", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI",
	"AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_AUTHORIZATION_TOKEN", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE",
	"AWS_ENDPOINT_URL", "AWS_CA_BUNDLE", "AWS_REGION", "AWS_DEFAULT_REGION",
}

// otherCloudPrefixes start the names of variables that hold credentials
// for other clouds and services. The sandbox refuses their providers; the
// variables go too, so nothing in the sandbox can sign a real request.
var otherCloudPrefixes = []string{
	"ARM_", "AZURE_", "GOOGLE_", "GCLOUD_", "CLOUDSDK_", "GCP_", "TF_TOKEN_", "TFE_", "TF_CLOUD_", "VAULT_",
	"DIGITALOCEAN_", "CLOUDFLARE_", "HCLOUD_", "OCI_", "ALICLOUD_", "SCW_", "LINODE_", "GITHUB_TOKEN", "GH_TOKEN",
	"GITLAB_TOKEN", "KUBECONFIG",
}

// Env returns the environment for commands that must reach the emulator.
func (inst *Instance) Env() []string {
	var env []string
	for _, kv := range os.Environ() {
		name := kv[:strings.IndexByte(kv, '=')]
		skip := strings.HasPrefix(name, "AWS_ENDPOINT_URL_")
		for _, p := range otherCloudPrefixes {
			if strings.HasPrefix(name, p) {
				skip = true
			}
		}
		for _, c := range credentialVars {
			if name == c {
				skip = true
			}
		}
		if !skip {
			env = append(env, kv)
		}
	}
	env = append(env,
		"AWS_ENDPOINT_URL="+inst.Endpoint,
		"AWS_REGION=us-east-1",
		"AWS_DEFAULT_REGION=us-east-1",
		"AWS_EC2_METADATA_DISABLED=true",
		"AWS_DISABLE_HOST_PREFIX_INJECTION=true",
		// S3 Control prefixes the host with the account id
		// (123456789012.127.0.0.1 does not resolve); subdomains of
		// localhost resolve to the loopback address.
		"AWS_ENDPOINT_URL_S3_CONTROL="+strings.Replace(inst.Endpoint, "127.0.0.1", "localhost", 1),
	)
	if inst.Engine.Name == "aws-emulator" {
		env = append(env,
			"AWS_SHARED_CREDENTIALS_FILE="+filepath.Join(inst.Dir, "emulator_credentials"),
			"AWS_CONFIG_FILE="+filepath.Join(inst.Dir, "config"),
			"AWS_CA_BUNDLE="+filepath.Join(inst.Dir, "ca.pem"),
		)
	} else {
		env = append(env, "AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test")
	}
	return env
}

// ClientEnv returns only the variables that point AWS clients at the
// emulator, to add to an existing environment: endpoint, region and the
// emulator's credentials. Static keys in the environment take precedence
// over profiles. It must not blank AWS_PROFILE: the AWS CLI reads an empty
// value as a profile named "" and fails.
func (inst *Instance) ClientEnv() []string {
	env := []string{
		"AWS_ENDPOINT_URL=" + inst.Endpoint,
		"AWS_REGION=us-east-1",
		"AWS_DEFAULT_REGION=us-east-1",
		"AWS_EC2_METADATA_DISABLED=true",
		"AWS_DISABLE_HOST_PREFIX_INJECTION=true",
		"AWS_ENDPOINT_URL_S3_CONTROL=" + strings.Replace(inst.Endpoint, "127.0.0.1", "localhost", 1),
	}
	if inst.Engine.Name == "aws-emulator" {
		return append(env,
			"AWS_SHARED_CREDENTIALS_FILE="+filepath.Join(inst.Dir, "emulator_credentials"),
			"AWS_CONFIG_FILE="+filepath.Join(inst.Dir, "config"),
			"AWS_CA_BUNDLE="+filepath.Join(inst.Dir, "ca.pem"),
		)
	}
	return append(env, "AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test")
}

// VerifyIdentity checks with the AWS CLI that requests reach the emulator
// account. It returns the account id.
func (inst *Instance) VerifyIdentity(ctx context.Context) (string, error) {
	if _, err := exec.LookPath("aws"); err != nil {
		return "", nil // the provider's allowed_account_ids still guards
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "aws", "sts", "get-caller-identity", "--query", "Account", "--output", "text")
	cmd.Env = inst.Env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("identity check failed: %s", strings.TrimSpace(string(out)))
	}
	account := strings.TrimSpace(string(out))
	if account != inst.Engine.Account {
		return account, fmt.Errorf("requests reach account %s, not the emulator account %s; refusing to apply", account, inst.Engine.Account)
	}
	return account, nil
}
