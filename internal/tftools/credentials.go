package tftools

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Credentials reports, per cloud, whether credentials are configured. It
// checks environment variable names, file existence and the names of the
// settings in the shared AWS files, never values.
func Credentials() map[string]string {
	home, _ := os.UserHomeDir()
	exists := func(p string) bool {
		_, err := os.Stat(filepath.Join(home, p))
		return err == nil
	}
	anyEnv := func(names ...string) bool {
		for _, n := range names {
			if os.Getenv(n) != "" {
				return true
			}
		}
		return false
	}
	out := map[string]string{}
	switch {
	case anyEnv("AWS_ACCESS_KEY_ID", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI"):
		out["AWS"] = "credentials in the environment"
	case anyEnv("AWS_PROFILE"):
		out["AWS"] = "profile " + os.Getenv("AWS_PROFILE")
	case awsFileCredentials(home):
		out["AWS"] = "profiles in ~/.aws (they may be expired)"
	default:
		out["AWS"] = "none detected"
	}
	switch {
	case anyEnv("ARM_CLIENT_ID", "ARM_USE_MSI", "ARM_USE_OIDC", "ARM_ACCESS_KEY"):
		out["Azure"] = "credentials in the environment"
	case exists(".azure/azureProfile.json") || exists(".azure/msal_token_cache.json"):
		out["Azure"] = "Azure CLI login (it may be expired)"
	default:
		out["Azure"] = "none detected"
	}
	switch {
	case anyEnv("GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_CREDENTIALS", "GOOGLE_OAUTH_ACCESS_TOKEN", "CLOUDSDK_AUTH_ACCESS_TOKEN"):
		out["Google Cloud"] = "credentials in the environment"
	case exists(".config/gcloud/application_default_credentials.json"):
		out["Google Cloud"] = "application default credentials (they may be expired)"
	default:
		out["Google Cloud"] = "none detected"
	}
	return out
}

// awsCredentialKeys are the settings that give an AWS profile
// credentials. A config file with only a region and an output format has
// none; counting it told the model there were credentials.
var awsCredentialKeys = map[string]bool{
	"aws_access_key_id": true, "credential_process": true, "credential_source": true, "role_arn": true,
	"web_identity_token_file": true, "sso_session": true, "sso_start_url": true, "login_session": true,
}

// awsFileCredentials reports whether the shared AWS files define
// credentials. It reads the names of settings only, never their values.
func awsFileCredentials(home string) bool {
	paths := []string{os.Getenv("AWS_SHARED_CREDENTIALS_FILE"), os.Getenv("AWS_CONFIG_FILE")}
	if paths[0] == "" {
		paths[0] = filepath.Join(home, ".aws", "credentials")
	}
	if paths[1] == "" {
		paths[1] = filepath.Join(home, ".aws", "config")
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if name, _, ok := strings.Cut(line, "="); ok && awsCredentialKeys[strings.ToLower(strings.TrimSpace(name))] {
				return true
			}
		}
	}
	return false
}

// CredentialsLine renders Credentials for the system prompt.
func CredentialsLine() string {
	c := Credentials()
	return "AWS: " + c["AWS"] + "; Azure: " + c["Azure"] + "; Google Cloud: " + c["Google Cloud"]
}

var credentialErrRE = regexp.MustCompile(`(?i)(no valid credential sources|unable to locate credentials|failed to refresh cached credentials|` +
	`get identity: get credentials|InvalidClientTokenId|ExpiredToken|UnrecognizedClientException|security token included in the request is invalid|` +
	`could not find default credentials|google: could not find|Attempted to load application default credentials|` +
	`You do not currently have an active account selected|gcloud auth login|Reauthentication required|` +
	`Please run 'az login'|az login|AADSTS\d+|building AzureRM Client|obtain a token|unable to build authorizer|` +
	`error configuring Terraform AWS Provider|no EC2 IMDS role found|AuthorizationFailed|AccessDenied.*sts)`)

// credentialHint explains plan failures caused by missing or expired
// credentials, so the agent reports them instead of working around them.
func credentialHint(output string) string {
	if !credentialErrRE.MatchString(output) {
		return ""
	}
	return "\n\nThis is a credentials problem in this environment, not a problem of the configuration. Do not work around it: " +
		"no fake or test credentials, no changes to provider arguments, no copies of the module in other directories. " +
		"Report that the plan could not run here, keep what validate and the quality gate verified, and continue. " +
		"tf_check already plans the module offline with mocked providers, which catches plan-time errors without credentials; " +
		"do not write your own mock test files for that. " +
		strings.TrimSpace("When the deployment target is sandbox, sandbox_apply can prove that AWS code deploys.")
}

// IsCredentialError reports whether Terraform output says that cloud
// credentials are missing or invalid.
func IsCredentialError(output string) bool { return credentialErrRE.MatchString(output) }
