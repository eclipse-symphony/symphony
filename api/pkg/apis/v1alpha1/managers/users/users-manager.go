/*
 * Copyright (c) Microsoft Corporation.
 * Licensed under the MIT license.
 * SPDX-License-Identifier: MIT
 */

package users

import (
	"context"
	"encoding/json"

	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/contexts"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/managers"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/observability"
	observ_utils "github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/observability/utils"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers/states"
	"github.com/eclipse-symphony/symphony/coa/pkg/logger"
	"golang.org/x/crypto/bcrypt"
)

var log = logger.NewLogger("coa.runtime")

type UsersManager struct {
	managers.Manager
	StateProvider states.IStateProvider
}

type UserState struct {
	Id           string   `json:"id"`
	PasswordHash string   `json:"passwordHash,omitempty"`
	Roles        []string `json:"roles,omitempty"`
}

func (s *UsersManager) Init(context *contexts.VendorContext, config managers.ManagerConfig, providers map[string]providers.IProvider) error {
	stateprovider, err := managers.GetVolatileStateProvider(config, providers)
	if err == nil {
		s.StateProvider = stateprovider
	} else {
		log.Errorf(" M (Users): failed to get state provider %+v", err)
		return err
	}

	return nil
}
func (t *UsersManager) DeleteUser(ctx context.Context, name string) error {
	ctx, span := observability.StartSpan("Users Manager", ctx, &map[string]string{
		"method": "DeleteUser",
	})
	var err error = nil
	defer observ_utils.CloseSpanWithError(span, &err)
	defer observ_utils.EmitUserDiagnosticsLogs(ctx, &err)
	log.InfofCtx(ctx, " M (Users): DeleteUser name %s", name)

	err = t.StateProvider.Delete(ctx, states.DeleteRequest{
		ID: name,
	})
	if err != nil {
		log.DebugfCtx(ctx, " M (Users) : failed to delete user %s", err)
		return err
	}
	return nil
}

func (t *UsersManager) UpsertUser(ctx context.Context, name string, password string, roles []string) error {
	ctx, span := observability.StartSpan("Users Manager", ctx, &map[string]string{
		"method": "UpsertUser",
	})
	var err error = nil
	defer observ_utils.CloseSpanWithError(span, &err)
	defer observ_utils.EmitUserDiagnosticsLogs(ctx, &err)
	log.InfofCtx(ctx, " M (Users): UpsertUser name %s", name)

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		log.DebugfCtx(ctx, " M (Users): failed to hash password: %v", err)
		return err
	}

	upsertRequest := states.UpsertRequest{
		Value: states.StateEntry{
			ID: name,
			Body: UserState{
				Id:           name,
				PasswordHash: string(passwordHash),
				Roles:        roles,
			},
		},
	}
	_, err = t.StateProvider.Upsert(ctx, upsertRequest)
	if err != nil {
		log.DebugfCtx(ctx, " M (Users) : failed to upsert user %v", err)
		return err
	}
	return nil
}
func (t *UsersManager) CheckUser(ctx context.Context, name string, password string) ([]string, bool) {
	ctx, span := observability.StartSpan("Users Manager", ctx, &map[string]string{
		"method": "CheckUser",
	})
	var err error = nil
	defer observ_utils.CloseSpanWithError(span, &err)
	defer observ_utils.EmitUserDiagnosticsLogs(ctx, &err)
	log.InfofCtx(ctx, " M (Users): CheckUser name %s", name)

	// bcrypt's comparison does not enforce the same input limit as hashing.
	if len(password) > 72 {
		err = bcrypt.ErrPasswordTooLong
		log.DebugfCtx(ctx, " M (Users): authentication failed: %v", err)
		return nil, false
	}

	getRequest := states.GetRequest{
		ID: name,
	}
	var user states.StateEntry
	user, err = t.StateProvider.Get(ctx, getRequest)
	if err != nil {
		log.DebugfCtx(ctx, " M (Users) : failed to get user %s states", err)
		return nil, false
	}
	var userState UserState
	bytes, _ := json.Marshal(user.Body)
	err = json.Unmarshal(bytes, &userState)
	if err != nil {
		return nil, false
	}

	err = bcrypt.CompareHashAndPassword([]byte(userState.PasswordHash), []byte(password))
	if err != nil {
		log.DebugCtx(ctx, " M (Users) : authentication failed")
		return nil, false
	}

	log.DebugCtx(ctx, " M (Users) : user authenticated")
	return userState.Roles, true
}
