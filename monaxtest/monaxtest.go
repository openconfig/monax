// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package monaxtest provides a utility function to start the SUT for Monax
// tests.
package monaxtest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	log "github.com/golang/glog"
	"github.com/openconfig/monax"
)

const (
	// EnvLeaveSUTOnInterrupt is the environment variable used to disable SUT
	// teardown when an interrupt or termination signal is received.
	EnvLeaveSUTOnInterrupt = "MONAX_LEAVE_SUT_ON_INTERRUPT"

	// SUTInterruptStopTimeout is the timeout for stopping the SUT after receiving
	// an interrupt or termination signal.
	SUTInterruptStopTimeout = 30 * time.Second
)

// Start creates, starts, and checks the health of the Monax SUT.
//
// If the SUT fails to start or is unhealthy after startup, it will be stopped
// and an error will be returned.  Otherwise, the SUT is returned.
//
// A background listener is registered to automatically stop the SUT on SIGINT
// (Ctrl+C) or SIGTERM (test timeout). This cleanup behavior on signal can be
// disabled by setting the env var MONAX_LEAVE_SUT_ON_INTERRUPT=true. This is
// to prevent SUT services from being left running when test exits abnormally.
//
// Example Usage:
//
//	var sut *monax.SUT
//
//	func TestMain(m *testing.M) {
//		ctx := context.Background()
//		var err error
//		sut, err = monaxtest.Start(ctx, &config, myRuntime.New)
//		if err != nil {
//			log.ExitContextf(ctx, "Failed to start SUT: %v", err)
//		}
//		defer func() {
//			if err := sut.Stop(ctx); err != nil {
//				log.ErrorContextf(ctx, "Failed to stop SUT: %v", err)
//			}
//		}()
//		m.Run()
//	}
//
//	func TestX(t *testing.T) {
//		ctx := t.Context()
//		if err := sut.Status(ctx); err != nil {
//			t.Fatalf("SUT is unhealthy: %v", err)
//		}
//		// use sut
//	}
func Start(ctx context.Context, config *monax.Config, newRuntimeFn monax.NewRuntimeFn) (*monax.SUT, error) {
	sut, err := monax.New(ctx, config, newRuntimeFn)
	if err != nil {
		return nil, fmt.Errorf("create SUT: %w", err)
	}

	startCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	sigCaught := make(chan struct{})
	listenForSignals(sigCaught, cancel, sut)

	if err := sut.Start(startCtx); err != nil {
		select {
		case <-sigCaught:
			// A signal was caught. listenForSignals is running sut.Stop().
			// Block here so that the caller does not prematurely exit before
			// teardown finishes and listenForSignals exits.
			select {}
		default:
			errs := fmt.Errorf("start SUT: %w", err)
			if ctx.Err() != nil {
				errs = errors.Join(errs, fmt.Errorf("start SUT: %w", ctx.Err()))
				ctx = context.WithoutCancel(ctx)
			}
			if err := sut.Stop(ctx); err != nil {
				errs = errors.Join(errs, fmt.Errorf("stop SUT: %w", err))
			}
			return nil, errs
		}
	}

	if err := sut.Status(startCtx); err != nil {
		select {
		case <-sigCaught:
			select {}
		default:
			errs := fmt.Errorf("unhealthy SUT: %w", err)
			if ctx.Err() != nil {
				errs = errors.Join(errs, fmt.Errorf("status SUT: %w", ctx.Err()))
				ctx = context.WithoutCancel(ctx)
			}
			if err := sut.Stop(ctx); err != nil {
				errs = errors.Join(errs, fmt.Errorf("stop SUT: %w", err))
			}
			return nil, errs
		}
	}

	return sut, nil
}

func listenForSignals(sigCaught chan struct{}, cancel context.CancelFunc, sut *monax.SUT) {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	stopCtx, stopCancel := context.WithTimeout(context.Background(), SUTInterruptStopTimeout)
	defer stopCancel()

	go func() {
		sig, ok := <-sigChan
		if !ok {
			log.WarningContextf(stopCtx, "Signal channel closed; skipping SUT teardown")
			return
		}

		// Reset signal handling so a second signal immediately force-kills if teardown hangs.
		signal.Reset(os.Interrupt, syscall.SIGTERM)

		// Notify Start() that a signal was caught and should wait for teardown.
		close(sigCaught)

		if leave, _ := strconv.ParseBool(os.Getenv(EnvLeaveSUTOnInterrupt)); leave {
			log.WarningContextf(stopCtx, "Caught signal %v; skipping SUT teardown (%s is set)", sig, EnvLeaveSUTOnInterrupt)
			syscall.Kill(syscall.Getpid(), sig.(syscall.Signal))
			return
		}

		log.WarningContextf(stopCtx, "Caught signal %v; stopping SUT...", sig)
		cancel()
		if err := sut.Stop(stopCtx); err != nil && !errors.Is(err, monax.ErrNotStarted) {
			log.ErrorContextf(stopCtx, "Failed to stop SUT on signal %v: %v", sig, err)
		}
		log.WarningContextf(stopCtx, "Teardown complete, re-raising signal")
		syscall.Kill(syscall.Getpid(), sig.(syscall.Signal))
	}()
}
