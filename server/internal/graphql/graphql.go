package graphql

import (
	"context"
	"net/http"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/99designs/gqlgen/graphql/playground"
	"github.com/meshery/meshery/server/handlers"
	"github.com/meshery/meshery/server/internal/graphql/dataloader"
	"github.com/meshery/meshery/server/internal/graphql/generated"
	"github.com/meshery/meshery/server/internal/graphql/resolver"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/broker"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/utils/broadcast"
)

type Options struct {
	Logger      logger.Handler
	BrokerConn  broker.Handler
	Config      *models.HandlerConfig
	URL         string
	Broadcaster broadcast.Broadcaster
}

// New returns a graphql handler instance
func New(opts Options) http.Handler {
	res := &resolver.Resolver{
		Log:                          opts.Logger,
		MeshSyncChannelPerK8sContext: make(map[string]chan struct{}),
		BrokerConn:                   opts.BrokerConn,
		Config:                       opts.Config,

		Broadcast: opts.Broadcaster,
	}

	config := generated.Config{
		Resolvers: res,
	}
	config.Directives.KubernetesMiddleware = func(ctx context.Context, obj interface{}, next graphql.Resolver) (res interface{}, err error) {

		handler, _ := ctx.Value(models.HandlerKey).(*handlers.Handler)
		user, _ := ctx.Value(models.UserCtxKey).(*models.User)
		provider, _ := ctx.Value(models.ProviderCtxKey).(models.Provider)
		ctx, err = handlers.KubernetesMiddleware(ctx, handler, provider, user, []string{})
		if err != nil {
			return nil, err
		}
		return next(ctx)
	}

	srv := handler.New(generated.NewExecutableSchema(config))

	// Cap query complexity at ~4x the highest observed legitimate query
	// (Meshery UI max: 23 in PerformanceProfilesQuery; mesheryctl: 0;
	// Playground __schema introspection: 0) to block alias/nesting DoS
	// before resolvers execute.
	const maxGraphQLQueryComplexity = 100
	srv.Use(extension.Introspection{})
	srv.Use(extension.FixedComplexityLimit(maxGraphQLQueryComplexity))

	// Only request/response transports. The schema has no `type Subscription`
	// any more, so the graphql-ws WebSocket transport served nothing — and its
	// upgrader accepted any Origin. Real-time surfaces use Server-Sent Events.
	srv.AddTransport(transport.POST{})
	srv.AddTransport(transport.GET{})

	dlMiddleware := dataloader.Middleware(func(ctx context.Context) models.GenericPersisterGetter {
		provider, _ := ctx.Value(models.ProviderCtxKey).(models.GenericPersisterGetter)
		return provider
	})

	return dlMiddleware(srv)
}

// NewPlayground returns a graphql playground instance
func NewPlayground(opts Options) http.Handler {
	return playground.Handler("GraphQL playground", opts.URL)
}
