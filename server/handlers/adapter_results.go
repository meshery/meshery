package handlers

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	// adapterSubscribeTimeout bounds how long an operation waits for the
	// listener to subscribe.
	adapterSubscribeTimeout = 5 * time.Second
	// A listener that lost its adapter retries for about a minute. After that it
	// slows down while an operation has no result yet, and stops otherwise. The
	// next operation starts a new one.
	adapterListenRetryInterval     = 2 * time.Second
	adapterListenMaxRetries        = 30
	adapterListenSlowRetryInterval = time.Minute
	// adapterKeepaliveInterval is how often the listener checks an idle
	// connection. gRPC servers reject pings more often than every 5 minutes.
	adapterKeepaliveInterval = 6 * time.Minute
	// adapterSubscriptionAckHeader is the response header adapters confirm a
	// subscription with. On a MeshName reply it means that the adapter confirms
	// subscriptions, and on an event stream that the stream is subscribed. It
	// must match the one in meshery-adapter-library.
	adapterSubscriptionAckHeader = "meshery-subscription-ack"
)

// adapterResultListeners saves the results of adapter operations. Adapters
// report a result only to clients that are subscribed at that moment, so the
// server keeps its own subscription instead of relying on an open event stream.
// There is one per adapter: adapters never drop a subscriber that has left.
type adapterResultListeners struct {
	mu         sync.Mutex
	byLocation map[string]*adapterResultListener
}

type adapterResultListener struct {
	// attempt is the current try to subscribe, replaced once it is over.
	attempt *adapterSubscribeAttempt
	// retry skips the wait before the next try.
	retry chan struct{}
}

// adapterSubscribeAttempt is done once the try worked or failed with err.
type adapterSubscribeAttempt struct {
	done chan struct{}
	err  error
}

func newAdapterSubscribeAttempt() *adapterSubscribeAttempt {
	return &adapterSubscribeAttempt{done: make(chan struct{})}
}

// listenForAdapterResults returns once the server is subscribed to the
// adapter's events, or an error if it can't be.
func (h *Handler) listenForAdapterResults(ctx context.Context, location string) error {
	ctx, cancel := context.WithTimeout(ctx, adapterSubscribeTimeout)
	defer cancel()
	var err error
	// The current try may have started before the adapter was up, so wait for
	// one more if it fails.
	for range 2 {
		attempt := h.currentAdapterSubscribeAttempt(location)
		select {
		case <-attempt.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if err = attempt.err; err == nil {
			return nil
		}
	}
	return err
}

// currentAdapterSubscribeAttempt starts the adapter's listener if needed, and
// skips its wait if it is between two tries.
func (h *Handler) currentAdapterSubscribeAttempt(location string) *adapterSubscribeAttempt {
	l := &h.adapterResults
	l.mu.Lock()
	defer l.mu.Unlock()
	listener, ok := l.byLocation[location]
	if !ok {
		if l.byLocation == nil {
			l.byLocation = map[string]*adapterResultListener{}
		}
		listener = &adapterResultListener{attempt: newAdapterSubscribeAttempt(), retry: make(chan struct{}, 1)}
		l.byLocation[location] = listener
		go h.runAdapterResultListener(location, listener)
		return listener.attempt
	}
	select {
	case <-listener.attempt.done: // subscribed
	case listener.retry <- struct{}{}:
	default:
	}
	return listener.attempt
}

func (h *Handler) runAdapterResultListener(location string, listener *adapterResultListener) {
	l := &h.adapterResults
	attempt := listener.attempt
	for retries := 0; ; retries++ {
		subscribed := false
		started := time.Now()
		err := h.collectAdapterResults(location, func() {
			subscribed = true
			close(attempt.done)
		})
		h.log.Debugf("stopped listening to adapter %s: %v", location, err)

		// Only a connection that lasted counts as recovered, so an adapter that
		// keeps dropping the stream isn't retried forever.
		if time.Since(started) > adapterListenMaxRetries*adapterListenRetryInterval {
			retries = 0
		}
		wait := adapterListenRetryInterval

		l.mu.Lock()
		if !subscribed {
			attempt.err = err
			close(attempt.done)
		}
		attempt = newAdapterSubscribeAttempt()
		listener.attempt = attempt
		if retries >= adapterListenMaxRetries && len(listener.retry) == 0 {
			if !h.adapterOperations.awaitingResult(location) {
				delete(l.byLocation, location)
				l.mu.Unlock()
				return
			}
			wait = adapterListenSlowRetryInterval
		}
		l.mu.Unlock()

		select {
		case <-listener.retry:
		case <-time.After(wait):
		}
	}
}

// collectAdapterResults saves the adapter's results until the connection ends.
func (h *Handler) collectAdapterResults(location string, onSubscribed func()) error {
	// Not tied to a request: the result arrives after the request is over.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mClient, err := meshes.CreateClient(ctx, location, grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: adapterKeepaliveInterval}))
	if err != nil {
		return err
	}
	defer func() { _ = mClient.Close() }()

	stream, err := mClient.MClient.StreamEvents(ctx, &meshes.EventsRequest{})
	if err != nil {
		return err
	}
	if err := awaitAdapterSubscription(ctx, cancel, mClient, stream); err != nil {
		return err
	}
	onSubscribed()

	for {
		event, err := stream.Recv()
		if err != nil {
			return err
		}
		h.saveAdapterResult(event, location)
	}
}

// awaitAdapterSubscription returns once the adapter has subscribed the stream.
// cancel ends the stream if that takes too long.
func awaitAdapterSubscription(ctx context.Context, cancel context.CancelFunc, mClient *meshes.MeshClient, stream grpc.ServerStreamingClient[meshes.EventsResponse]) error {
	ackCtx, stop := context.WithTimeout(ctx, adapterSubscribeTimeout)
	defer stop()
	var info metadata.MD
	if _, err := mClient.MClient.MeshName(ackCtx, &meshes.MeshNameRequest{}, grpc.Header(&info)); err != nil {
		return err
	}
	if len(info.Get(adapterSubscriptionAckHeader)) == 0 {
		// An older adapter doesn't confirm subscriptions. Its reply only means
		// that it is up, so a result sent right away can still be lost.
		return nil
	}

	// Header has no timeout of its own. The header belongs to this stream, so a
	// late one of an earlier stream can't be taken for it.
	keepStream := context.AfterFunc(ackCtx, cancel)
	header, err := stream.Header()
	if !keepStream() {
		return ackCtx.Err()
	}
	if err != nil {
		return err
	}
	if len(header.Get(adapterSubscriptionAckHeader)) == 0 {
		return status.Error(codes.Unavailable, "the adapter ended the event stream before it confirmed the subscription")
	}
	return nil
}

// saveAdapterResult saves the event for the user who started the operation. An
// adapter known under two addresses has two listeners that both get the event,
// so only the one the operation was sent through saves it.
func (h *Handler) saveAdapterResult(event *meshes.EventsResponse, location string) {
	owner, ok := h.adapterOperations.owner(event.GetOperationId())
	if !ok || owner.location != location {
		return
	}
	h.adapterOperations.markReported(event.GetOperationId())
	userID := uuid.FromStringOrNil(owner.userID)
	// In the background, so a provider that hangs doesn't hold up the results of
	// other users.
	go h.persistAndPublish(owner.provider, owner.token, userID, buildAdapterEvent(event, userID))
}

// buildAdapterEvent converts an adapter's event to a Meshery event.
func buildAdapterEvent(event *meshes.EventsResponse, userID core.Uuid) *events.Event {
	builder := events.NewEvent().FromSystem(uuid.FromStringOrNil(event.Component)).
		WithSeverity(events.Informational).WithDescription(event.Summary).WithCategory(event.ComponentName).WithAction("deploy").FromOwner(userID)
	if strings.Contains(event.Summary, "removed") {
		builder.WithAction("undeploy")
	}

	switch event.EventType {
	case meshes.EventType_WARN:
		builder.WithSeverity(events.Warning)
	case meshes.EventType_ERROR:
		builder.WithSeverity(events.Error)
	default:
		return builder.Build()
	}
	err := errors.New(event.ErrorCode, errors.Alert, []string{event.Summary}, []string{event.Details}, []string{event.ProbableCause}, []string{event.SuggestedRemediation})
	builder.WithMetadata(map[string]interface{}{
		"error": err,
	})
	return builder.Build()
}
