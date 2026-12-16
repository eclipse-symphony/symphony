/*
 * Copyright (c) Microsoft Corporation.
 * Licensed under the MIT license.
 * SPDX-License-Identifier: MIT
 */

package http

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2"
	observability "github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/observability"
	observ_utils "github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/observability/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func TestTraceStateFromHeader(t *testing.T) {
	request := &fasthttp.Request{
		Header: fasthttp.RequestHeader{},
	}
	request.Header.Add("tracestate", "vendorname1=opaqueValue1,vendorname2=opaqueValue2")
	state := tracestateFromRequest(request)
	val := state.Get("vendorname1")
	assert.Equal(t, "opaqueValue1", val)
	val = state.Get("vendorname2")
	assert.Equal(t, "opaqueValue2", val)
}

func TestTraceStateFromHeaderNil(t *testing.T) {
	request := &fasthttp.Request{
		Header: fasthttp.RequestHeader{},
	}

	state := tracestateFromRequest(request)
	assert.Nil(t, state)
}

func TestTraceStateFromHeaderEmpty(t *testing.T) {
	request := &fasthttp.Request{
		Header: fasthttp.RequestHeader{},
	}
	request.Header.Add("tracestate", "")
	state := tracestateFromRequest(request)
	assert.Nil(t, state)
}

func TestTraceStateFromHeaderBadFormat(t *testing.T) {
	request := &fasthttp.Request{
		Header: fasthttp.RequestHeader{},
	}
	request.Header.Add("tracestate", "as;lkgjdgasgasgjsdkgjas;ldgkj;kjg")
	state := tracestateFromRequest(request)
	assert.Nil(t, state)
}
func TestTraceStateFromHeaderConfusedFormat1(t *testing.T) {
	request := &fasthttp.Request{
		Header: fasthttp.RequestHeader{},
	}
	request.Header.Add("tracestate", "a=b=c")
	state := tracestateFromRequest(request)
	assert.Nil(t, state)
}
func TestTraceStateFromHeaderConfusedFormat2(t *testing.T) {
	request := &fasthttp.Request{
		Header: fasthttp.RequestHeader{},
	}
	request.Header.Add("tracestate", "a==c")
	state := tracestateFromRequest(request)
	assert.Nil(t, state)
}
func TestTraceStateFromHeaderWithSpaces(t *testing.T) {
	request := &fasthttp.Request{
		Header: fasthttp.RequestHeader{},
	}
	request.Header.Add("tracestate", "  		vendorname1 = opaqueValue1, vendorname2 = opaqueValue2 ")
	state := tracestateFromRequest(request)
	val := state.Get("vendorname1")
	assert.Equal(t, "opaqueValue1", val)
	val = state.Get("vendorname2")
	assert.Equal(t, "opaqueValue2", val)
}

func TestSpanContextFromW3CString1(t *testing.T) {
	ctx, ok := SpanContextFromW3CString("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	assert.True(t, ok)
	assert.Equal(t, "00f067aa0ba902b7", ctx.SpanID().String())
	assert.Equal(t, "4bf92f3577b34da6a3ce929d0e0e4736", ctx.TraceID().String())
	assert.Equal(t, trace.TraceFlags(0x1), ctx.TraceFlags())
}
func TestSpanContextFromW3CString2(t *testing.T) {
	ctx, ok := SpanContextFromW3CString("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00")
	assert.True(t, ok)
	assert.Equal(t, "00f067aa0ba902b7", ctx.SpanID().String())
	assert.Equal(t, "4bf92f3577b34da6a3ce929d0e0e4736", ctx.TraceID().String())
	assert.Equal(t, trace.TraceFlags(0x0), ctx.TraceFlags())
}
func TestSpanContextFromW3CStringInvalidTraceId(t *testing.T) {
	_, ok := SpanContextFromW3CString("00-00000000000000000000000000000000-00f067aa0ba902b7-00")
	assert.False(t, ok)
}

func TestSpanContextFromW3CStringInvalidParentId(t *testing.T) {
	_, ok := SpanContextFromW3CString("00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-00")
	assert.False(t, ok)
}
func TestSpanContextFromW3CStringEmpty(t *testing.T) {
	_, ok := SpanContextFromW3CString("")
	assert.False(t, ok)
}

func TestTracing(t *testing.T) {
	tracing := Tracing{
		Observability: observability.Observability{},
	}
	config := observability.ObservabilityConfig{}
	config.Pipelines = []observability.PipelineConfig{
		{
			Exporter: observability.ExporterConfig{
				Type:       "tracing.exporters.console",
				BackendUrl: "",
				Sampler: observability.SamplerConfig{
					SampleRate: "always",
				},
			},
		},
	}
	var buf v1alpha2.SafeBuffer
	tracing.Observability.Buffer = &buf
	previousProvider := otel.GetTracerProvider()
	previousPropagator := otel.GetTextMapPropagator()
	require.NoError(t, tracing.Observability.Init(config))
	provider, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider)
	require.True(t, ok, "console tracing should install an SDK tracer provider")
	t.Cleanup(func() {
		otel.SetTracerProvider(previousProvider)
		otel.SetTextMapPropagator(previousPropagator)
		assert.NoError(t, provider.Shutdown(context.Background()))
	})

	const successPath = "/v1/success"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := &fasthttp.Server{
		Handler: tracing.Tracing(func(ctx *fasthttp.RequestCtx) {
			if string(ctx.Path()) != successPath || !ctx.IsGet() {
				ctx.Error("Unsupported path", fasthttp.StatusNotFound)
				return
			}
			ctx.SetBodyString("Hello, World!")
		}),
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	t.Cleanup(func() {
		assert.NoError(t, listener.Close())
		assert.NoError(t, <-serveErr)
	})

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx, span := observability.StartSpan("HTTP-Test-Client", ctx, nil)
	defer span.End()

	client := &http.Client{}
	req, err := http.NewRequestWithContext(ctx, fasthttp.MethodGet, "http://"+listener.Addr().String()+successPath, nil)
	require.NoError(t, err)
	req.Close = true
	observ_utils.PropagateSpanContextToHttpRequestHeader(req)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	respBody, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "Hello, World!", string(respBody))

	require.NoError(t, provider.ForceFlush(ctx))
	var exportedSpan struct {
		Name                string
		SpanContext, Parent struct{ TraceID, SpanID string }
		Attributes          []map[string]string
	}
	require.NoError(t, json.Unmarshal([]byte(buf.String()), &exportedSpan))

	assert.Equal(t, span.SpanContext().TraceID().String(), exportedSpan.SpanContext.TraceID)
	assert.Equal(t, span.SpanContext().TraceID().String(), exportedSpan.Parent.TraceID)
	assert.Equal(t, span.SpanContext().SpanID().String(), exportedSpan.Parent.SpanID)
	assert.Equal(t, successPath, exportedSpan.Name)
	assert.ElementsMatch(t, []map[string]string{
		{"path": successPath},
		{"vendor": "success"},
		{"method": fasthttp.MethodGet},
		{"status": "200"},
	}, exportedSpan.Attributes)
}
