package resolver

import (
	"context"
	"database/sql"

	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
)

func (r *Resolver) getTelemetryComps(ctx context.Context, provider models.Provider, k8sContextIDs []string) ([]*model.TelemetryComp, error) {
	if len(k8sContextIDs) == 0 {
		return nil, ErrEmptyCurrentK8sContext
	}

	components := make([]*model.TelemetryComp, 0)
	// Degrade gracefully when the provider or persister DB is uninitialized
	// rather than failing the GraphQL query before MeshSync data is ready.
	if provider == nil {
		return components, nil
	}
	db := provider.GetGenericPersister()
	if db == nil || db.DB == nil {
		return components, nil
	}

	query := `
	SELECT rom.name, rs.attribute, rst.attribute
	FROM kubernetes_resources kr
	INNER JOIN kubernetes_resource_object_meta rom ON kr.id = rom.id
	INNER JOIN kubernetes_resource_specs rs ON kr.id = rs.id
	INNER JOIN kubernetes_resource_statuses rst ON kr.id = rst.id
	WHERE kr.kind = 'Service' AND kr.cluster_id IN (?) AND rom.name IS NOT NULL AND rom.name != ''
	`

	rows, err := db.Raw(query, k8sContextIDs).Rows()
	if err != nil {
		if r != nil && r.Log != nil {
			r.Log.Error(ErrGettingTelemetryComponents(err))
		}
		return nil, err
	}

	defer func() {
		if closeErr := rows.Close(); closeErr != nil && r != nil && r.Log != nil {
			r.Log.Error(closeErr)
		}
	}()
	for rows.Next() {
		var name, spec, status sql.NullString
		if err := rows.Scan(&name, &spec, &status); err != nil {
			if r != nil && r.Log != nil {
				r.Log.Error(ErrGettingTelemetryComponents(err))
			}
			return nil, err
		}
		// Defense in depth: the query already filters NULL and empty names.
		if !name.Valid || name.String == "" {
			continue
		}

		if utils.SliceContains(helpers.TelemetryComps, name.String) {
			components = append(components, &model.TelemetryComp{
				Name:   name.String,
				Spec:   spec.String,
				Status: status.String,
			})
		}
	}
	if err := rows.Err(); err != nil {
		if r != nil && r.Log != nil {
			r.Log.Error(ErrGettingTelemetryComponents(err))
		}
		return nil, err
	}
	return components, nil
}
