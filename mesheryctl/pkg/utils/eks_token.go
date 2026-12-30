package utils

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/smithy-go/logging"
	"github.com/meshery/meshkit/utils/kubernetes/cloudauth"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	authv1 "k8s.io/client-go/pkg/apis/clientauthentication/v1"
	"k8s.io/client-go/tools/auth/exec"
)

// EKSExecCredential mints one credential for the cluster supplied by client-go.
func EKSExecCredential(ctx context.Context, region, id, profile, clusterHash string, stdin io.Reader, stderr io.Writer) (*authv1.ExecCredential, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	obj, cluster, err := exec.LoadExecCredentialFromEnv()
	request, ok := obj.(*authv1.ExecCredential)
	if err != nil || !ok || request == nil || cluster == nil {
		return nil, ErrInvalidArgument(errors.New("expected a v1 ExecCredential with cluster information in KUBERNETES_EXEC_INFO"))
	}
	if clusterHash != eksClusterHash(region, id, cluster.Host, cluster.CAData) ||
		!x509.NewCertPool().AppendCertsFromPEM(cluster.CAData) {
		return nil, ErrInvalidArgument(errors.New("EKS cluster information does not match the provisioned cluster"))
	}

	// The SDK also reads these variables when no profile option is supplied.
	if profile == "" && eksProfile() != "" {
		return nil, ErrInvalidArgument(errors.New("EKS was configured without a profile; unset AWS_PROFILE and AWS_DEFAULT_PROFILE or provision again with a profile"))
	}

	// The SDK applies role options more than once. Collect each MFA device once
	// and prompt before MeshKit starts its credential retrieval deadline.
	codes := make(map[string]string)
	loadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cfg, err := loadEKSConfig(loadCtx, region, profile, config.WithLogger(logging.Nop{}),
		config.WithAssumeRoleCredentialOptions(func(o *stscreds.AssumeRoleOptions) {
			if request.Spec.Interactive && o.SerialNumber != nil {
				device := *o.SerialNumber
				codes[device] = ""
				o.TokenProvider = func() (string, error) { return codes[device], nil }
			}
		}))
	if err != nil {
		if errors.As(err, &config.AssumeRoleTokenProviderNotSetError{}) {
			return nil, ErrInvalidArgument(errors.New("AWS MFA requires interactive input or a pre-authenticated session"))
		}
		return nil, ErrInvalidArgument(errors.New("unable to load AWS configuration for EKS; check the shared profile and environment credentials"))
	}

	for device := range codes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		prompt := "Assume Role MFA token code: "
		if len(codes) > 1 {
			prompt = fmt.Sprintf("Assume Role MFA token code for %q: ", device)
		}
		if _, err := fmt.Fprint(stderr, prompt); err != nil {
			return nil, err
		}
		code, err := readEKSMFACode(ctx, stdin)
		if err != nil {
			return nil, err
		}
		codes[device] = code
	}

	token, err := cloudauth.MintEKSToken(ctx, cfg, id, cluster)
	if err != nil {
		return nil, err
	}
	// Give client-go a refresh margin without extending shorter AWS sessions.
	expiry := metav1.NewTime(token.Expiry)
	if refresh := time.Now().Add(14 * time.Minute); refresh.Before(token.Expiry) {
		expiry = metav1.NewTime(refresh)
	}
	return &authv1.ExecCredential{
		TypeMeta: metav1.TypeMeta{APIVersion: authv1.SchemeGroupVersion.String(), Kind: "ExecCredential"},
		Status:   &authv1.ExecCredentialStatus{Token: token.AccessToken, ExpirationTimestamp: &expiry},
	}, nil
}

// The exec process can exit on cancellation even when stdin is still blocked.
func readEKSMFACode(ctx context.Context, stdin io.Reader) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	input := make(chan string, 1)
	go func() {
		var code string
		if _, err := fmt.Fscanln(stdin, &code); err != nil {
			code = ""
		}
		input <- code
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case code := <-input:
		if code == "" {
			return "", ErrInvalidArgument(errors.New("unable to read AWS MFA code"))
		}
		return code, nil
	}
}
