/*
 * Copyright (c) Microsoft Corporation.
 * Licensed under the MIT license.
 * SPDX-License-Identifier: MIT
 */

package vendors

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/eclipse-symphony/symphony/api/constants"
	sym_mgr "github.com/eclipse-symphony/symphony/api/pkg/apis/v1alpha1/managers"
	"github.com/eclipse-symphony/symphony/api/pkg/apis/v1alpha1/utils"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/managers"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers/states"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers/states/memorystate"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/vendors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func initVendor(t *testing.T, properties map[string]string) UsersVendor {
	t.Setenv(constants.JWTSigningKeyEnvName, "test-signing-key")
	vendor, err := initVendorWithError(properties)
	require.NoError(t, err)
	return vendor
}

func initVendorWithError(properties map[string]string) (UsersVendor, error) {
	p := memorystate.MemoryStateProvider{}
	p.Init(memorystate.MemoryStateProviderConfig{})
	vendor := UsersVendor{}
	err := vendor.Init(vendors.VendorConfig{
		Properties: properties,
		Managers: []managers.ManagerConfig{
			{
				Name: "users-manager",
				Type: "managers.symphony.users",
				Properties: map[string]string{
					"providers.volatilestate": "mem-state",
				},
				Providers: map[string]managers.ProviderConfig{
					"mem-state": {
						Type:   "providers.state.memory",
						Config: memorystate.MemoryStateProviderConfig{},
					},
				},
			},
		},
	}, []managers.IManagerFactroy{
		&sym_mgr.SymphonyManagerFactory{},
	}, map[string]map[string]providers.IProvider{
		"users-manager": map[string]providers.IProvider{
			"mem-state": &p,
		},
	}, nil)
	return vendor, err
}

func TestInit(t *testing.T) {
	initVendor(t, nil)
}

func TestInitRequiresSigningKey(t *testing.T) {
	t.Setenv(constants.JWTSigningKeyEnvName, "")
	_, err := initVendorWithError(nil)
	require.Error(t, err)
}

func TestAuth(t *testing.T) {
	authRequest := utils.AuthRequest{
		UserName: "admin",
		Password: "",
	}
	data, _ := json.Marshal(authRequest)
	vendor := initVendor(t, map[string]string{"test-users": "true"})
	response := vendor.onAuth(v1alpha2.COARequest{
		Context: context.Background(),
		Method:  "POST",
		Body:    data,
	})
	assert.Equal(t, response.State, v1alpha2.OK)
}

func TestUnauthorized(t *testing.T) {
	authRequest := utils.AuthRequest{
		UserName: "abc",
		Password: "",
	}
	data, _ := json.Marshal(authRequest)
	vendor := initVendor(t, map[string]string{"test-users": "true"})
	response := vendor.onAuth(v1alpha2.COARequest{
		Context: context.Background(),
		Method:  "POST",
		Body:    data,
	})
	assert.Equal(t, response.State, v1alpha2.Unauthorized)
}

func TestDemoUsersDisabledByDefault(t *testing.T) {
	vendor := initVendor(t, nil)
	entries, _, err := vendor.UsersManager.StateProvider.List(context.Background(), states.ListRequest{})
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestUsersEndpoints(t *testing.T) {
	vendor := initVendor(t, nil)
	vendor.Route = "user"
	endpoints := vendor.GetEndpoints()
	assert.NotNil(t, endpoints)
	assert.Equal(t, "user/auth", endpoints[len(endpoints)-1].Route)
}
