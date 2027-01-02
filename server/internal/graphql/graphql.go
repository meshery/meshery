package graphql

import (
	"context"
	"net/http"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/errcode"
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
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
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
	const maxGraphQLSchemaSelections = 2
	srv.Use(extension.Introspection{})
	srv.Use(&boundedComplexityLimit{
		limit:       maxGraphQLQueryComplexity,
		schemaLimit: maxGraphQLSchemaSelections,
	})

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

// boundedComplexityLimit enforces a fixed query complexity cap with fragment
// memoization and early-exit budgeting so deeply nested fragment spreads cannot
// trigger exponential complexity-calculation work (CWE-407).
type boundedComplexityLimit struct {
	limit       int
	schemaLimit int
	es          graphql.ExecutableSchema
}

func (b *boundedComplexityLimit) ExtensionName() string {
	return "ComplexityLimit"
}

func (b *boundedComplexityLimit) Validate(schema graphql.ExecutableSchema) error {
	b.es = schema
	return nil
}

func (b *boundedComplexityLimit) MutateOperationContext(ctx context.Context, opCtx *graphql.OperationContext) *gqlerror.Error {
	op := opCtx.Doc.Operations.ForName(opCtx.OperationName)
	if op == nil {
		return nil
	}
	w := boundedComplexityWalker{
		es:          b.es,
		schema:      b.es.Schema(),
		vars:        opCtx.Variables,
		limit:       b.limit,
		schemaLimit: b.schemaLimit,
		fragCache:   make(map[string]int),
	}
	c := w.selectionSetComplexity(ctx, op.SelectionSet, 0)
	if w.schemaLimit > 0 && w.schemaCount > w.schemaLimit {
		err := gqlerror.Errorf("operation has %d __schema selections, which exceeds the limit of %d", w.schemaCount, w.schemaLimit)
		errcode.Set(err, "COMPLEXITY_LIMIT_EXCEEDED")
		return err
	}
	if c > b.limit {
		err := gqlerror.Errorf("operation has complexity %d, which exceeds the limit of %d", c, b.limit)
		errcode.Set(err, "COMPLEXITY_LIMIT_EXCEEDED")
		return err
	}
	return nil
}

type boundedComplexityWalker struct {
	es          graphql.ExecutableSchema
	schema      *ast.Schema
	vars        map[string]any
	limit       int
	schemaLimit int
	schemaCount int
	fragCache   map[string]int
}

func (w *boundedComplexityWalker) selectionSetComplexity(ctx context.Context, set ast.SelectionSet, running int) int {
	total := 0
	for _, sel := range set {
		var add int
		switch s := sel.(type) {
		case *ast.Field:
			fieldDef := w.schema.Types[s.Definition.Type.Name()]
			if fieldDef.Name == "__Schema" {
				w.schemaCount++
				if w.schemaLimit > 0 && w.schemaCount > w.schemaLimit {
					return total
				}
				continue
			}
			var child int
			switch fieldDef.Kind {
			case ast.Object, ast.Interface, ast.Union:
				child = w.selectionSetComplexity(ctx, s.SelectionSet, running+total)
				if running+total+child > w.limit {
					return total + child + 1
				}
			}
			args := s.ArgumentMap(w.vars)
			add = w.fieldCost(ctx, s.ObjectDefinition, s.Name, child, args)
		case *ast.FragmentSpread:
			if cached, ok := w.fragCache[s.Name]; ok {
				add = cached
			} else {
				add = w.selectionSetComplexity(ctx, s.Definition.SelectionSet, running+total)
				w.fragCache[s.Name] = add
			}
		case *ast.InlineFragment:
			add = w.selectionSetComplexity(ctx, s.SelectionSet, running+total)
		}
		total += add
		if running+total > w.limit {
			return total
		}
	}
	return total
}

func (w *boundedComplexityWalker) fieldCost(ctx context.Context, def *ast.Definition, field string, child int, args map[string]any) int {
	if def.Kind == ast.Interface {
		maxCost := 0
		for _, impl := range w.schema.GetPossibleTypes(def) {
			if c, ok := w.es.Complexity(ctx, impl.Name, field, child, args); ok && c >= 1 {
				if c > maxCost {
					maxCost = c
				}
			} else if child+1 > maxCost {
				maxCost = child + 1
			}
		}
		return maxCost
	}
	if c, ok := w.es.Complexity(ctx, def.Name, field, child, args); ok && c >= 1 {
		return c
	}
	return child + 1
}
