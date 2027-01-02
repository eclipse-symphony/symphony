/*
 * Copyright (c) Microsoft Corporation.
 * Licensed under the MIT license.
 * SPDX-License-Identifier: MIT
 */

package vendors

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/eclipse-symphony/symphony/api/constants"
	"github.com/eclipse-symphony/symphony/api/pkg/apis/v1alpha1/managers/users"
	"github.com/eclipse-symphony/symphony/api/pkg/apis/v1alpha1/utils"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/managers"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/observability"
	observ_utils "github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/observability/utils"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers/pubsub"
	utils2 "github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/utils"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/vendors"
	"github.com/eclipse-symphony/symphony/coa/pkg/logger"
	"github.com/golang-jwt/jwt/v4"
	"github.com/valyala/fasthttp"
)

var rLog = logger.NewLogger("coa.runtime")

type UsersVendor struct {
	vendors.Vendor
	UsersManager *users.UsersManager
	signingKey   []byte
}

func (o *UsersVendor) GetInfo() vendors.VendorInfo {
	return vendors.VendorInfo{
		Version:  o.Vendor.Version,
		Name:     "Users",
		Producer: "Microsoft",
	}
}

func (e *UsersVendor) Init(config vendors.VendorConfig, factories []managers.IManagerFactroy, providers map[string]map[string]providers.IProvider, pubsubProvider pubsub.IPubSubProvider) error {
	err := e.Vendor.Init(config, factories, providers, pubsubProvider)
	if err != nil {
		return err
	}
	for _, m := range e.Managers {
		if c, ok := m.(*users.UsersManager); ok {
			e.UsersManager = c
		}
	}
	if e.UsersManager == nil {
		return v1alpha2.NewCOAError(nil, "users manager is not supplied", v1alpha2.MissingConfig)
	}
	signingKey := os.Getenv(constants.JWTSigningKeyEnvName)
	if signingKey == "" {
		return v1alpha2.NewCOAError(nil, fmt.Sprintf("%s environment variable is not set", constants.JWTSigningKeyEnvName), v1alpha2.MissingConfig)
	}
	e.signingKey = []byte(signingKey)
	if config.Properties != nil && config.Properties["test-users"] == "true" {
		for _, name := range []string{"admin", "reader", "developer", "device-manager", "operator"} {
			if err := e.UsersManager.UpsertUser(context.Background(), name, "", nil); err != nil {
				return fmt.Errorf("initialize test user %q: %w", name, err)
			}
		}
	}

	return nil
}

func (o *UsersVendor) GetEndpoints() []v1alpha2.Endpoint {
	route := "users"
	if o.Route != "" {
		route = o.Route
	}
	return []v1alpha2.Endpoint{
		{
			Methods: []string{fasthttp.MethodPost},
			Route:   route + "/auth",
			Version: o.Version,
			Handler: o.onAuth,
		},
	}
}

func (c *UsersVendor) onAuth(request v1alpha2.COARequest) v1alpha2.COAResponse {
	ctx, span := observability.StartSpan("Users Vendor", request.Context, &map[string]string{
		"method": "onAuth",
	})
	defer span.End()
	log.InfofCtx(ctx, "V (Users): authenticate user %s", request.Method)

	var authRequest utils.AuthRequest
	err := utils2.UnmarshalJson(request.Body, &authRequest)
	if err != nil {
		log.ErrorfCtx(ctx, "V (Users): onAuth failed to unmarshall request body, error: %+v", err)
		return observ_utils.CloseSpanWithCOAResponse(span, v1alpha2.COAResponse{
			State: v1alpha2.Unauthorized,
			Body:  []byte(err.Error()),
		})
	}
	roles, b := c.UsersManager.CheckUser(ctx, authRequest.UserName, authRequest.Password)
	if !b {
		return observ_utils.CloseSpanWithCOAResponse(span, v1alpha2.COAResponse{
			State: v1alpha2.Unauthorized,
			Body:  []byte("login failed"),
		})
	}

	claims := MyCustomClaims{
		authRequest.UserName,
		jwt.RegisteredClaims{
			// A usual scenario is to set the expiration time relative to the current time
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(24 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			NotBefore: jwt.NewNumericDate(time.Now()),
			Issuer:    "symphony",
			Subject:   "symphony",
			ID:        "1",
			Audience:  []string{"*"},
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	ss, _ := token.SignedString(c.signingKey)

	log.InfofCtx(ctx, "V (Users): onAuth succeeded, user: %s", authRequest.UserName)
	rolesJSON, _ := json.Marshal(roles)
	resp := v1alpha2.COAResponse{
		State:       v1alpha2.OK,
		Body:        []byte(fmt.Sprintf(`{"accessToken":"%s", "tokenType": "Bearer", "username": "%s", "roles": %s}`, ss, authRequest.UserName, rolesJSON)),
		ContentType: "application/json",
	}
	observ_utils.UpdateSpanStatusFromCOAResponse(span, resp)
	return resp
}
