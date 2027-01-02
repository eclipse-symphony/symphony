/*
 * Copyright (c) Microsoft Corporation.
 * Licensed under the MIT license.
 * SPDX-License-Identifier: MIT
 */

package users

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/managers"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers/states"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers/states/memorystate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestInit(t *testing.T) {
	stateProvider := &memorystate.MemoryStateProvider{}
	stateProvider.Init(memorystate.MemoryStateProviderConfig{})
	manager := UsersManager{
		StateProvider: stateProvider,
	}
	config := managers.ManagerConfig{
		Properties: map[string]string{
			"providers.volatilestate": "StateProvider",
		},
	}
	providers := make(map[string]providers.IProvider)
	providers["StateProvider"] = stateProvider
	err := manager.Init(nil, config, providers)
	assert.Nil(t, err)
}

func TestUpsertAndDelete(t *testing.T) {
	stateProvider := &memorystate.MemoryStateProvider{}
	stateProvider.Init(memorystate.MemoryStateProviderConfig{})
	manager := UsersManager{
		StateProvider: stateProvider,
	}
	config := managers.ManagerConfig{
		Properties: map[string]string{
			"providers.volatilestate": "StateProvider",
		},
	}
	providers := make(map[string]providers.IProvider)
	providers["StateProvider"] = stateProvider
	err := manager.Init(nil, config, providers)
	assert.Nil(t, err)
	err = manager.UpsertUser(context.Background(), "test", "password", []string{"testrole"})
	assert.Nil(t, err)
	err = manager.DeleteUser(context.Background(), "test")
	assert.Nil(t, err)
}

func TestUpsertAndCheck(t *testing.T) {
	stateProvider := &memorystate.MemoryStateProvider{}
	stateProvider.Init(memorystate.MemoryStateProviderConfig{})
	manager := UsersManager{
		StateProvider: stateProvider,
	}
	config := managers.ManagerConfig{
		Properties: map[string]string{
			"providers.volatilestate": "StateProvider",
		},
	}
	providers := make(map[string]providers.IProvider)
	providers["StateProvider"] = stateProvider
	err := manager.Init(nil, config, providers)
	assert.Nil(t, err)
	roles := []string{"testrole"}
	err = manager.UpsertUser(context.Background(), "test", "password", roles)
	assert.Nil(t, err)
	rolescheck, res := manager.CheckUser(context.Background(), "test", "wrongpassword")
	assert.False(t, res)
	assert.Nil(t, rolescheck)
	rolescheck, res = manager.CheckUser(context.Background(), "test", "password")
	assert.Equal(t, roles, rolescheck)
	assert.True(t, res)
	err = manager.DeleteUser(context.Background(), "test")
	assert.Nil(t, err)
}

func TestPasswordHashUsesRandomSalt(t *testing.T) {
	ctx := context.Background()
	stateProvider := &memorystate.MemoryStateProvider{}
	require.NoError(t, stateProvider.Init(memorystate.MemoryStateProviderConfig{}))
	manager := UsersManager{StateProvider: stateProvider}

	var hashes []string
	for i := 0; i < 2; i++ {
		require.NoError(t, manager.UpsertUser(ctx, "test", "password", nil))
		entry, err := stateProvider.Get(ctx, states.GetRequest{ID: "test"})
		require.NoError(t, err)
		data, err := json.Marshal(entry.Body)
		require.NoError(t, err)
		var user UserState
		require.NoError(t, json.Unmarshal(data, &user))
		require.NoError(t, bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte("password")))
		hashes = append(hashes, user.PasswordHash)
	}
	assert.NotEqual(t, hashes[0], hashes[1])
}

func TestPasswordLengthLimit(t *testing.T) {
	ctx := context.Background()
	stateProvider := &memorystate.MemoryStateProvider{}
	require.NoError(t, stateProvider.Init(memorystate.MemoryStateProviderConfig{}))
	manager := UsersManager{StateProvider: stateProvider}
	password := strings.Repeat("a", 72)

	require.NoError(t, manager.UpsertUser(ctx, "test", password, nil))
	require.ErrorIs(t, manager.UpsertUser(ctx, "test", password+"b", nil), bcrypt.ErrPasswordTooLong)
	_, ok := manager.CheckUser(ctx, "test", password+"b")
	assert.False(t, ok)
	_, ok = manager.CheckUser(ctx, "test", password)
	assert.True(t, ok)
}
