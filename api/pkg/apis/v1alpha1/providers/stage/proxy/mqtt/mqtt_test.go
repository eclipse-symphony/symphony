/*
 * Copyright (c) Microsoft Corporation.
 * Licensed under the MIT license.
 * SPDX-License-Identifier: MIT
 */

package mqtt

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/eclipse-symphony/symphony/api/pkg/apis/v1alpha1/model"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/contexts"
	gmqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInitWithMap(t *testing.T) {
	config := MQTTProxyStageProviderConfig{}
	provider := MQTTProxyStageProvider{}
	err := provider.Init(config)
	assert.Nil(t, err)
}
func TestSuccessfulProcess(t *testing.T) {
	testMQTT := os.Getenv("TEST_MQTT")
	if testMQTT == "" {
		t.Skip("Skipping because TEST_MQTT enviornment variable is not set")
	}

	config := MQTTProxyStageProviderConfig{}
	provider := MQTTProxyStageProvider{}
	err := provider.Init(config)
	assert.Nil(t, err)

	proxyProperties := MQTTProxyProperties{
		BrokerAddress:      "tcp://localhost:1883",
		RequestTopic:       "test-request",
		ResponseTopic:      "test-response",
		TimeoutSeconds:     50,
		KeepAliveSeconds:   2,
		PingTimeoutSeconds: 1,
	}

	opts := gmqtt.NewClientOptions().AddBroker(proxyProperties.BrokerAddress).SetClientID("test-sender")
	opts.SetKeepAlive(time.Duration(proxyProperties.KeepAliveSeconds) * time.Second)
	opts.SetPingTimeout(time.Duration(proxyProperties.PingTimeoutSeconds) * time.Second)

	c := gmqtt.NewClient(opts)
	if token := c.Connect(); token.Wait() && token.Error() != nil {
		panic(token.Error())
	}
	if token := c.Subscribe(proxyProperties.RequestTopic, 1, func(client gmqtt.Client, msg gmqtt.Message) {
		var request v1alpha2.COARequest
		json.Unmarshal(msg.Payload(), &request)
		var response v1alpha2.COAResponse
		response.State = v1alpha2.OK
		response.Metadata = make(map[string]string)
		response.Metadata["request-id"] = request.Metadata["request-id"]
		state := model.StageStatus{
			Status: v1alpha2.Done,
			Outputs: map[string]interface{}{
				"foo": "bar",
			},
		}
		stateData, _ := json.Marshal(state)
		response.Body = stateData
		data, _ := json.Marshal(response)
		if token := client.Publish(proxyProperties.ResponseTopic, 1, false, data); token.Wait() && token.Error() != nil {
			err = token.Error()
			panic(err)
		}

	}); token.Wait() && token.Error() != nil {
		if token.Error().Error() != "subscription exists" {
			panic(token.Error())
		}
	}

	result, paused, err := provider.Process(context.TODO(), contexts.ManagerContext{}, v1alpha2.ActivationData{
		Inputs: map[string]interface{}{
			"foo": "bar",
		},
		Proxy: &v1alpha2.ProxySpec{
			Config: map[string]interface{}{
				"brokerAddress": proxyProperties.BrokerAddress,
				"requestTopic":  proxyProperties.RequestTopic,
				"responseTopic": proxyProperties.ResponseTopic,
				"timeout":       5,
			},
		},
	})
	assert.Nil(t, err)
	assert.False(t, paused)
	assert.NotNil(t, result)
	assert.Equal(t, "bar", result["foo"])
}
func TestFailedProcess(t *testing.T) {
	testMQTT := os.Getenv("TEST_MQTT")
	if testMQTT == "" {
		t.Skip("Skipping because TEST_MQTT enviornment variable is not set")
	}

	config := MQTTProxyStageProviderConfig{}
	provider := MQTTProxyStageProvider{}
	err := provider.Init(config)
	assert.Nil(t, err)

	proxyProperties := MQTTProxyProperties{
		BrokerAddress:      "tcp://localhost:1883",
		RequestTopic:       "test-request",
		ResponseTopic:      "test-response",
		TimeoutSeconds:     50,
		KeepAliveSeconds:   2,
		PingTimeoutSeconds: 1,
	}

	opts := gmqtt.NewClientOptions().AddBroker(proxyProperties.BrokerAddress).SetClientID("test-sender")
	opts.SetKeepAlive(time.Duration(proxyProperties.KeepAliveSeconds) * time.Second)
	opts.SetPingTimeout(time.Duration(proxyProperties.PingTimeoutSeconds) * time.Second)

	c := gmqtt.NewClient(opts)
	if token := c.Connect(); token.Wait() && token.Error() != nil {
		panic(token.Error())
	}
	if token := c.Subscribe(proxyProperties.RequestTopic, 1, func(client gmqtt.Client, msg gmqtt.Message) {
		var request v1alpha2.COARequest
		json.Unmarshal(msg.Payload(), &request)
		var response v1alpha2.COAResponse
		response.State = v1alpha2.InternalError
		response.Metadata = make(map[string]string)
		response.Metadata["request-id"] = request.Metadata["request-id"]
		state := model.StageStatus{
			Status: v1alpha2.Done,
			Outputs: map[string]interface{}{
				"foo": "bar",
			},
		}
		stateData, _ := json.Marshal(state)
		response.Body = stateData
		data, _ := json.Marshal(response)
		if token := client.Publish(proxyProperties.ResponseTopic, 1, false, data); token.Wait() && token.Error() != nil {
			err = token.Error()
			panic(err)
		}

	}); token.Wait() && token.Error() != nil {
		if token.Error().Error() != "subscription exists" {
			panic(token.Error())
		}
	}

	_, _, err = provider.Process(context.TODO(), contexts.ManagerContext{}, v1alpha2.ActivationData{
		Inputs: map[string]interface{}{
			"foo": "bar",
		},
		Proxy: &v1alpha2.ProxySpec{
			Config: map[string]interface{}{
				"brokerAddress": proxyProperties.BrokerAddress,
				"requestTopic":  proxyProperties.RequestTopic,
				"responseTopic": proxyProperties.ResponseTopic,
				"timeout":       5,
			},
		},
	})
	assert.Equal(t, err.(v1alpha2.COAError).State, v1alpha2.InternalError)
}
func TestNoProcessor(t *testing.T) {
	testMQTT := os.Getenv("TEST_MQTT")
	if testMQTT == "" {
		t.Skip("Skipping because TEST_MQTT enviornment variable is not set")
	}

	config := MQTTProxyStageProviderConfig{}
	provider := MQTTProxyStageProvider{}
	err := provider.Init(config)
	assert.Nil(t, err)

	proxyProperties := MQTTProxyProperties{
		BrokerAddress:      "tcp://localhost:1883",
		RequestTopic:       "test-request",
		ResponseTopic:      "test-response",
		TimeoutSeconds:     5,
		KeepAliveSeconds:   2,
		PingTimeoutSeconds: 1,
	}

	_, _, err = provider.Process(context.TODO(), contexts.ManagerContext{}, v1alpha2.ActivationData{
		Inputs: map[string]interface{}{
			"foo": "bar",
		},
		Proxy: &v1alpha2.ProxySpec{
			Config: map[string]interface{}{
				"brokerAddress": proxyProperties.BrokerAddress,
				"requestTopic":  proxyProperties.RequestTopic,
				"responseTopic": proxyProperties.ResponseTopic,
				"timeout":       5,
			},
		},
	})
	assert.Equal(t, err.(v1alpha2.COAError).State, v1alpha2.InternalError)
}

func TestProcessInvalidTLSConfig(t *testing.T) {
	dir := t.TempDir()
	invalidCA := filepath.Join(dir, "invalid-ca.crt")
	require.NoError(t, os.WriteFile(invalidCA, []byte("not a certificate"), 0600))
	tests := []struct {
		name   string
		config map[string]interface{}
		want   string
	}{
		{"missing CA", map[string]interface{}{"caCertPath": filepath.Join(dir, "missing.crt")}, "failed to read CA certificate"},
		{"invalid CA", map[string]interface{}{"caCertPath": invalidCA}, "valid PEM"},
		{"certificate without key", map[string]interface{}{"clientCertPath": "client.crt"}, "both clientCertPath and clientKeyPath"},
		{"key without certificate", map[string]interface{}{"clientKeyPath": "client.key"}, "both clientCertPath and clientKeyPath"},
		{"unreadable client pair", map[string]interface{}{"clientCertPath": filepath.Join(dir, "missing.crt"), "clientKeyPath": filepath.Join(dir, "missing.key")}, "failed to load client certificate and key"},
		{"plaintext broker", map[string]interface{}{"brokerAddress": "tcp://localhost:1", "useTLS": true}, "requires an ssl://"},
		{"certificates on plaintext broker", map[string]interface{}{"brokerAddress": "tcp://localhost:1", "caCertPath": invalidCA}, "requires an ssl://"},
		{"invalid string TLS flag", map[string]interface{}{"useTLS": "yes"}, "useTLS must be true, false"},
		{"numeric TLS flag", map[string]interface{}{"useTLS": 1}, "useTLS must be true, false"},
		{"null TLS flag", map[string]interface{}{"useTLS": nil}, "useTLS must be true, false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := map[string]interface{}{"brokerAddress": "mqtts://localhost:1"}
			for key, value := range tt.config {
				config[key] = value
			}
			provider := MQTTProxyStageProvider{}
			_, _, err := provider.Process(context.Background(), contexts.ManagerContext{}, v1alpha2.ActivationData{
				Proxy: &v1alpha2.ProxySpec{Config: config},
			})
			require.ErrorContains(t, err, tt.want)
			var coaErr v1alpha2.COAError
			require.ErrorAs(t, err, &coaErr)
			assert.Equal(t, v1alpha2.BadRequest, coaErr.State)
		})
	}
}

func TestProcessMTLS(t *testing.T) {
	if os.Getenv("TEST_MQTT_MTLS_ENABLED") == "" {
		t.Skip("Set TEST_MQTT_MTLS_ENABLED to run with a local mosquitto broker")
	}
	if _, err := exec.LookPath("mosquitto"); err != nil {
		t.Fatal("TEST_MQTT_MTLS_ENABLED requires mosquitto on PATH")
	}
	dir := t.TempDir()
	caPath, serverCert, serverKey, clientCert, clientKey := generateProxyTLSCerts(t, dir)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	plainListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	plainPort := plainListener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())
	require.NoError(t, plainListener.Close())
	aclPath := filepath.Join(dir, "aclfile")
	require.NoError(t, os.WriteFile(aclPath, []byte("user symphony-client\ntopic readwrite test-request/#\ntopic readwrite test-response/#\n"), 0600))
	configPath := filepath.Join(dir, "mosquitto.conf")
	require.NoError(t, os.WriteFile(configPath, []byte(fmt.Sprintf(
		"per_listener_settings true\nlistener %d 127.0.0.1\ncafile %s\ncertfile %s\nkeyfile %s\nrequire_certificate true\nuse_identity_as_username true\nallow_anonymous false\nacl_file %s\nlistener %d 127.0.0.1\nallow_anonymous true\n",
		port, caPath, serverCert, serverKey, aclPath, plainPort)), 0600))
	logPath := filepath.Join(dir, "mosquitto.log")
	logFile, err := os.Create(logPath)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, logFile.Close()) })
	broker := exec.Command("mosquitto", "-c", configPath, "-v")
	broker.Stdout, broker.Stderr = logFile, logFile
	require.NoError(t, broker.Start())
	done := make(chan struct{})
	go func() {
		_ = broker.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		select {
		case <-done:
			return
		default:
		}
		if err := broker.Process.Signal(os.Interrupt); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("stop mosquitto: %v", err)
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			if err := broker.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
				t.Errorf("kill mosquitto: %v", err)
			}
			<-done
		}
	})
	ready := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond)
		if err == nil {
			require.NoError(t, conn.Close())
			ready = true
			break
		}
		select {
		case <-done:
			log, err := os.ReadFile(logPath)
			require.NoError(t, err)
			t.Fatalf("mosquitto exited: %s", log)
		case <-time.After(25 * time.Millisecond):
		}
	}
	require.True(t, ready, "mosquitto did not start")
	caPEM, err := os.ReadFile(caPath)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(caPEM))
	cert, err := tls.LoadX509KeyPair(clientCert, clientKey)
	require.NoError(t, err)
	address := fmt.Sprintf("mqtts://localhost:%d", port)
	client := gmqtt.NewClient(gmqtt.NewClientOptions().AddBroker(address).SetClientID("test-runner").
		SetOrderMatters(false).SetConnectTimeout(3 * time.Second).
		SetTLSConfig(&tls.Config{RootCAs: roots, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}))
	wait := func(token gmqtt.Token) {
		t.Helper()
		require.True(t, token.WaitTimeout(5*time.Second), "MQTT operation timed out")
		require.NoError(t, token.Error())
	}
	wait(client.Connect())
	t.Cleanup(func() { client.Disconnect(250) })
	wait(client.Subscribe("test-request", 1, func(_ gmqtt.Client, message gmqtt.Message) {
		var request v1alpha2.COARequest
		if !assert.NoError(t, json.Unmarshal(message.Payload(), &request)) {
			return
		}
		body, err := json.Marshal(model.StageStatus{
			Status: v1alpha2.Done, Outputs: map[string]interface{}{"foo": "bar"},
		})
		if !assert.NoError(t, err) {
			return
		}
		response, err := json.Marshal(v1alpha2.COAResponse{
			State: v1alpha2.OK, Body: body, Metadata: request.Metadata,
		})
		if !assert.NoError(t, err) {
			return
		}
		token := client.Publish("test-response", 1, false, response)
		if assert.True(t, token.WaitTimeout(5*time.Second), "response publish timed out") {
			assert.NoError(t, token.Error())
		}
	}))
	tests := []struct {
		name   string
		flag   interface{}
		mutate func(map[string]interface{})
		want   string
	}{
		{name: "boolean true enables TLS", flag: true},
		{name: "string true enables TLS", flag: "true"},
		{name: "certificate paths without flag"},
		{name: "boolean false does not disable secure scheme", flag: false},
		{name: "string false does not disable secure scheme", flag: "false"},
		{name: "plaintext without TLS settings", mutate: func(config map[string]interface{}) {
			config["brokerAddress"] = fmt.Sprintf("tcp://127.0.0.1:%d", plainPort)
			delete(config, "clientID")
			delete(config, "caCertPath")
			delete(config, "clientCertPath")
			delete(config, "clientKeyPath")
		}},
		{name: "untrusted CA", flag: true, mutate: func(config map[string]interface{}) { delete(config, "caCertPath") }, want: "unknown authority"},
		{name: "missing client certificate", flag: true, mutate: func(config map[string]interface{}) {
			delete(config, "clientCertPath")
			delete(config, "clientKeyPath")
		}, want: "failed to connect to MQTT broker"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := map[string]interface{}{
				"brokerAddress": address, "clientID": "stage-proxy",
				"requestTopic": "test-request", "responseTopic": "test-response",
				"caCertPath": caPath, "clientCertPath": clientCert, "clientKeyPath": clientKey,
				"timeoutSeconds": 5,
			}
			if tt.flag != nil {
				config["useTLS"] = tt.flag
			}
			if tt.mutate != nil {
				tt.mutate(config)
			}
			provider := MQTTProxyStageProvider{}
			result, paused, err := provider.Process(context.Background(), contexts.ManagerContext{}, v1alpha2.ActivationData{
				Proxy: &v1alpha2.ProxySpec{Config: config},
			})
			if tt.want != "" {
				require.ErrorContains(t, err, tt.want)
				return
			}
			require.NoError(t, err)
			assert.False(t, paused)
			assert.Equal(t, "bar", result["foo"])
		})
	}
	log, err := os.ReadFile(logPath)
	require.NoError(t, err)
	assert.Contains(t, string(log), "as stage-proxy", "configured clientID was not used")
}

func generateProxyTLSCerts(t *testing.T, dir string) (string, string, string, string, string) {
	t.Helper()
	writePEM := func(name, kind string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600))
		return path
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "stage-proxy-test-ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	require.NoError(t, err)
	caPath := writePEM("ca.crt", "CERTIFICATE", caDER)
	sign := func(name string, serial int64, usage x509.ExtKeyUsage) (string, string) {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		template := &x509.Certificate{
			SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage},
		}
		if usage == x509.ExtKeyUsageServerAuth {
			template.DNSNames = []string{"localhost"}
			template.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		}
		der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
		require.NoError(t, err)
		keyDER, err := x509.MarshalECPrivateKey(key)
		require.NoError(t, err)
		return writePEM(name+".crt", "CERTIFICATE", der), writePEM(name+".key", "EC PRIVATE KEY", keyDER)
	}
	serverCert, serverKey := sign("localhost", 2, x509.ExtKeyUsageServerAuth)
	clientCert, clientKey := sign("symphony-client", 3, x509.ExtKeyUsageClientAuth)
	return caPath, serverCert, serverKey, clientCert, clientKey
}
