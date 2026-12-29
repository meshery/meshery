package utils

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"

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
	if err != nil || !ok {
		return nil, ErrInvalidArgument(errors.New("expected a v1 ExecCredential with cluster information in KUBERNETES_EXEC_INFO"))
	}
	if cluster == nil {
		return nil, ErrInvalidArgument(errors.New("EKS exec credential requires cluster information in KUBERNETES_EXEC_INFO"))
	}
	if clusterHash != eksClusterHash(region, id, cluster.Host, cluster.CAData) ||
		!x509.NewCertPool().AppendCertsFromPEM(cluster.CAData) {
		return nil, ErrInvalidArgument(errors.New("EKS cluster information does not match the provisioned cluster"))
	}

	if profile == "" {
		profile = eksProfile()
	}
	cfg, err := loadEKSConfig(ctx, region, profile, config.WithLogger(logging.Nop{}),
		config.WithAssumeRoleCredentialOptions(func(o *stscreds.AssumeRoleOptions) {
			if request.Spec.Interactive {
				o.TokenProvider = func() (string, error) {
					if _, err := fmt.Fprint(stderr, "Assume Role MFA token code: "); err != nil {
						return "", err
					}
					var code string
					_, err := fmt.Fscanln(stdin, &code)
					return code, err
				}
			}
		}))
	if err != nil {
		if errors.As(err, &config.AssumeRoleTokenProviderNotSetError{}) {
			return nil, ErrInvalidArgument(errors.New("AWS MFA requires interactive input or a pre-authenticated session"))
		}
		return nil, ErrInvalidArgument(errors.New("unable to load AWS configuration for EKS; check the shared profile and environment credentials"))
	}

	token, err := cloudauth.MintEKSToken(ctx, cfg, id, cluster)
	if err != nil {
		return nil, err
	}
	expiry := metav1.NewTime(token.Expiry)
	return &authv1.ExecCredential{
		TypeMeta: metav1.TypeMeta{APIVersion: authv1.SchemeGroupVersion.String(), Kind: "ExecCredential"},
		Status:   &authv1.ExecCredentialStatus{Token: token.AccessToken, ExpirationTimestamp: &expiry},
	}, nil
}
