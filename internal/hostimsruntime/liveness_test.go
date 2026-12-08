package hostimsruntime

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"vocat/internal/vowifi"
	"vocat/internal/vowifi/ims"
)

type failureWatchSession struct {
	*fakeSession
	failures chan error
}

func (s *failureWatchSession) Failures() <-chan error { return s.failures }

type healthCheckAccess struct {
	*fakeAccess
	check func(context.Context) error
}

func (a *healthCheckAccess) CheckBearerAlive(ctx context.Context) error {
	if a.check != nil {
		return a.check(ctx)
	}
	return nil
}

func TestRuntimeWatchMarksRegistrationLostOnSessionFailure(t *testing.T) {
	sess := &failureWatchSession{fakeSession: registeredSession(), failures: make(chan error, 1)}
	acc := &fakeAccess{}
	rt, err := newRuntimeWith(Config{
		DeviceID: "line-1",
		Prepare:  func(context.Context) (Access, error) { return acc, nil },
	}, func(vowifi.AKAProvider, ims.Config) (vowifi.IMSProvider, error) {
		return providerFunc(func(context.Context, vowifi.IMSRequest) (vowifi.IMSSession, error) { return sess, nil }), nil
	}, func(Access) cardProvisioning {
		return testCard()
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Stop(context.Background()) }()

	sess.failures <- errors.New("sip transport died")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap := rt.Snapshot()
		if snap.State == Failed && snap.Failure == "registration_lost" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected Failed(registration_lost), got %+v", rt.Snapshot())
}

func TestRuntimeWatchMarksRegistrationLostAfterConsecutiveBearerFailures(t *testing.T) {
	var checks atomic.Int32
	var failMode atomic.Int32 // 0=ok, 1=fail-once, 2=always-fail
	sess := registeredSession()
	acc := &healthCheckAccess{
		fakeAccess: &fakeAccess{},
		check: func(context.Context) error {
			n := checks.Add(1)
			switch failMode.Load() {
			case 1:
				if n == 1 {
					return errors.New("transient error")
				}
				return nil
			case 2:
				return errors.New("bearer gone")
			default:
				return nil
			}
		},
	}
	failMode.Store(1)
	rt, err := newRuntimeWith(Config{
		DeviceID:            "line-1",
		HealthCheckInterval: 10 * time.Millisecond,
		Prepare:             func(context.Context) (Access, error) { return acc, nil },
	}, func(vowifi.AKAProvider, ims.Config) (vowifi.IMSProvider, error) {
		return providerFunc(func(context.Context, vowifi.IMSRequest) (vowifi.IMSSession, error) { return sess, nil }), nil
	}, func(Access) cardProvisioning {
		return testCard()
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rt.Stop(context.Background()) }()

	// Wait for at least 3 checks: 1st failed, 2nd & 3rd succeeded -> must stay Ready.
	deadline := time.Now().Add(2 * time.Second)
	for checks.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if snap := rt.Snapshot(); !snap.Ready || snap.State != Ready {
		t.Fatalf("transient single failure caused registration loss: %+v", snap)
	}

	failMode.Store(2)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap := rt.Snapshot()
		if snap.State == Failed && snap.Failure == "registration_lost" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("consecutive bearer failures did not mark registration_lost: %+v", rt.Snapshot())
}
