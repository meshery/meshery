package root

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
)

var eksCmd = &cobra.Command{Use: "eks", Short: "Authenticate to Amazon EKS"}

var eksGetTokenCmd = &cobra.Command{
	Use:   "get-token",
	Short: "Return a Kubernetes exec credential for a provisioned EKS cluster",
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(errors.New("get-token accepts no positional arguments"))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, _ []string) error {
		region, _ := cmd.Flags().GetString("region")
		name, _ := cmd.Flags().GetString("cluster-name")
		id, _ := cmd.Flags().GetString("cluster-id")
		profile, _ := cmd.Flags().GetString("profile")
		hash, _ := cmd.Flags().GetString("cluster-sha256")
		if region == "" || hash == "" || (name == "") == (id == "") {
			return utils.ErrInvalidArgument(errors.New("supply --region, --cluster-sha256 and exactly one of --cluster-name or --cluster-id"))
		}
		if id == "" {
			id = name
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
		defer cancel()
		credential, err := utils.EKSExecCredential(ctx, region, id, profile, hash, cmd.InOrStdin(), cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(credential)
	},
}

func init() {
	flags := eksGetTokenCmd.Flags()
	flags.String("region", "", "AWS signing region")
	flags.String("cluster-name", "", "Regional EKS cluster name")
	flags.String("cluster-id", "", "Local EKS cluster ID on Outposts")
	flags.String("profile", "", "Shared AWS profile")
	flags.String("cluster-sha256", "", "Fingerprint of the provisioned EKS cluster")
	eksCmd.AddCommand(eksGetTokenCmd)
}
