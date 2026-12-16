/*
 * Copyright (c) Microsoft Corporation.
 * Licensed under the MIT license.
 * SPDX-License-Identifier: MIT
 */

package solutionversion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/eclipse-symphony/symphony/api/pkg/apis/v1alpha1/managers/solutionversion/metrics"
	"github.com/eclipse-symphony/symphony/api/pkg/apis/v1alpha1/model"
	sp "github.com/eclipse-symphony/symphony/api/pkg/apis/v1alpha1/providers"
	tgt "github.com/eclipse-symphony/symphony/api/pkg/apis/v1alpha1/providers/target"
	api_utils "github.com/eclipse-symphony/symphony/api/pkg/apis/v1alpha1/utils"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/contexts"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/managers"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/observability"
	observ_utils "github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/observability/utils"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers"
	config "github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers/config"
	"github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers/keylock"
	secret "github.com/eclipse-symphony/symphony/coa/pkg/apis/v1alpha2/providers/secret"
	"github.com/eclipse-symphony/symphony/coa/pkg/logger"
)

var (
	log                 = logger.NewLogger("coa.runtime")
	apiOperationMetrics *metrics.Metrics
)

const (
	SYMPHONY_AGENT string = "/symphony-agent:"
	ENV_NAME       string = "SYMPHONY_AGENT_ADDRESS"

	// DeploymentType_Update indicates the type of deployment is Update. This is
	// to give a deployment status on Symphony Target deployment.
	DeploymentType_Update string = "Target Update"
	// DeploymentType_Delete indicates the type of deployment is Delete. This is
	// to give a deployment status on Symphony Target deployment.
	DeploymentType_Delete string = "Target Delete"

	Summary         = "Summary"
	DeploymentState = "DeployState"
)

type SolutionVersionManager struct {
	SummaryManager
	TargetProviders map[string]tgt.ITargetProvider
	ConfigProvider  config.IExtConfigProvider
	SecretProvider  secret.ISecretProvider
	KeyLockProvider keylock.IKeyLockProvider
	IsTarget        bool
	TargetNames     []string
	TargetNamespace string
	ApiClientHttp   api_utils.ApiClient
}

type SolutionVersionManagerDeploymentState struct {
	Spec  model.DeploymentSpec  `json:"spec,omitempty"`
	State model.DeploymentState `json:"state,omitempty"`
}

func (s *SolutionVersionManager) Init(context *contexts.VendorContext, config managers.ManagerConfig, providers map[string]providers.IProvider) error {
	err := s.SummaryManager.Init(context, config, providers)
	if err != nil {
		return err
	}
	s.TargetProviders = make(map[string]tgt.ITargetProvider)
	for k, v := range providers {
		if p, ok := v.(tgt.ITargetProvider); ok {
			s.TargetProviders[k] = p
		}
	}

	keylockprovider, err := managers.GetKeyLockProvider(config, providers)
	if err == nil {
		s.KeyLockProvider = keylockprovider
	} else {
		return err
	}

	configProvider, err := managers.GetExtConfigProvider(config, providers)
	if err == nil {
		s.ConfigProvider = configProvider
	} else {
		return err
	}

	secretProvider, err := managers.GetSecretProvider(config, providers)
	if err == nil {
		s.SecretProvider = secretProvider
	} else {
		return err
	}

	if v, ok := config.Properties["isTarget"]; ok {
		b, err := strconv.ParseBool(v)
		if err == nil || b {
			s.IsTarget = b
		}
	}

	targetNames := ""

	if v, ok := config.Properties["targetNames"]; ok {
		targetNames = v
	}
	sTargetName := os.Getenv("SYMPHONY_TARGET_NAME")
	if sTargetName != "" {
		targetNames = sTargetName
	}

	s.TargetNames = strings.Split(targetNames, ",")

	s.TargetNamespace = "default"
	if v, ok := config.Properties["targetNamespace"]; ok && strings.TrimSpace(v) != "" {
		s.TargetNamespace = v
	}

	if s.IsTarget {
		if len(s.TargetNames) == 0 {
			return errors.New("target mode is set but target name is not set")
		}
	}

	if apiOperationMetrics == nil {
		apiOperationMetrics, err = metrics.New()
		if err != nil {
			return err
		}
	}
	s.ApiClientHttp, err = api_utils.GetParentApiClient(s.Context.SiteInfo.CurrentSite.BaseUrl)
	if err != nil {
		return err
	}
	return nil
}

func (s *SolutionVersionManager) GetSummary(ctx context.Context, summaryId string, name string, namespace string) (model.SummaryResult, error) {
	return s.SummaryManager.GetSummary(ctx, fmt.Sprintf("%s-%s", "summary", summaryId), name, namespace)
}

func (s *SolutionVersionManager) DeleteSummary(ctx context.Context, summaryId string, namespace string) error {
	// Slient side delete summary is soft delete: will only add a deleted flag.
	return s.SummaryManager.DeleteSummary(ctx, summaryId, namespace, true)
}

func (s *SolutionVersionManager) sendHeartbeat(ctx context.Context, id string, namespace string, remove bool, stopCh chan struct{}) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	action := v1alpha2.HeartBeatUpdate
	if remove {
		action = v1alpha2.HeartBeatDelete
	}
	for {
		select {
		case <-ticker.C:
			log.DebugfCtx(ctx, " M (SolutionVersion): sendHeartbeat, id: %s, namespace: %s, remove:%v", id, namespace, remove)
			s.VendorContext.Publish("heartbeat", v1alpha2.Event{
				Body: v1alpha2.HeartBeatData{
					JobId:     id,
					Scope:     namespace,
					Action:    action,
					Time:      time.Now().UTC(),
					JobAction: v1alpha2.JobUpdate,
				},
				Metadata: map[string]string{
					"namespace": namespace,
				},
				Context: ctx,
			})
		case <-stopCh:
			return // Exit the goroutine when the stop signal is received
		}
	}
}

func (s *SolutionVersionManager) cleanupHeartbeat(ctx context.Context, id string, namespace string, remove bool) {
	if !remove {
		return
	}

	log.DebugfCtx(ctx, " M (SolutionVersion): cleanupHeartbeat, id: %s, namespace: %s", id, namespace)
	s.VendorContext.Publish("heartbeat", v1alpha2.Event{
		Body: v1alpha2.HeartBeatData{
			JobId:     id,
			JobAction: v1alpha2.JobDelete,
		},
		Metadata: map[string]string{
			"namespace": namespace,
		},
		Context: ctx,
	})
}

func (s *SolutionVersionManager) Reconcile(ctx context.Context, deployment model.DeploymentSpec, remove bool, namespace string, targetName string) (model.SummarySpec, error) {
	s.KeyLockProvider.Lock(api_utils.GenerateKeyLockName(namespace, deployment.Instance.ObjectMeta.Name)) // && used as split character
	defer s.KeyLockProvider.UnLock(api_utils.GenerateKeyLockName(namespace, deployment.Instance.ObjectMeta.Name))

	ctx, span := observability.StartSpan("SolutionVersion Manager", ctx, &map[string]string{
		"method": "Reconcile",
	})
	var err error = nil
	defer observ_utils.CloseSpanWithError(span, &err)
	defer observ_utils.EmitUserDiagnosticsLogs(ctx, &err)

	log.InfofCtx(ctx, " M (SolutionVersion): reconciling deployment.InstanceName: %s, deployment.SolutionVersionName: %s, remove: %t, namespace: %s, targetName: %s, generation: %s, jobID: %s",
		deployment.Instance.ObjectMeta.Name,
		deployment.SolutionVersionName,
		remove,
		namespace,
		targetName,
		deployment.Generation,
		deployment.JobID)

	if deployment.IsInActive {
		log.InfofCtx(ctx, " M (SolutionVersion): deployment is not active, remove the deployment")
		remove = true
	}
	summary := model.SummarySpec{
		TargetResults:       make(map[string]model.TargetResultSpec),
		TargetCount:         len(deployment.Targets),
		SuccessCount:        0,
		AllAssignedDeployed: false,
		JobID:               deployment.JobID,
	}

	deploymentType := DeploymentType_Update
	if remove {
		deploymentType = DeploymentType_Delete
	}
	summary.IsRemoval = remove
	summaryId := deployment.Instance.ObjectMeta.GetSummaryId()
	if summaryId == "" {
		log.ErrorfCtx(ctx, " M (SolutionVersion): object GUID is null: %+v", err)
		return summary, err
	}

	err = s.saveSummaryProgress(ctx, deployment.Instance.ObjectMeta.Name, summaryId, deployment.Generation, deployment.Hash, summary, namespace)
	if err != nil {
		log.ErrorfCtx(ctx, " M (SolutionVersion): failed to save summary progress: %+v", err)
		return summary, err
	}
	defer func() {
		if r := recover(); r == nil {
			log.DebugfCtx(ctx, " M (SolutionVersion): Reconcile conclude Summary. Namespace: %v, deployment instance: %v, summary message: %v", namespace, deployment.Instance, summary.SummaryMessage)
			// DO NOT REMOVE THIS COMMENT
			// gofail: var beforeConcludeSummary string
			s.concludeSummary(ctx, deployment.Instance.ObjectMeta.Name, summaryId, deployment.Generation, deployment.Hash, summary, namespace)
		} else {
			log.ErrorfCtx(ctx, " M (SolutionVersion): panic happens: %v", debug.Stack())
			panic(r)
		}
	}()

	defer func() {
		s.cleanupHeartbeat(ctx, deployment.Instance.ObjectMeta.Name, namespace, remove)
	}()

	stopCh := make(chan struct{})
	defer close(stopCh)
	go s.sendHeartbeat(ctx, deployment.Instance.ObjectMeta.Name, namespace, remove, stopCh)

	// get the components count for the deployment
	componentCount := len(deployment.SolutionVersion.Spec.Components)
	apiOperationMetrics.ApiComponentCount(
		componentCount,
		metrics.ReconcileOperation,
		metrics.UpdateOperationType,
	)

	if s.VendorContext != nil && s.VendorContext.EvaluationContext != nil {
		context := s.VendorContext.EvaluationContext.Clone()
		context.DeploymentSpec = deployment
		context.Value = deployment
		context.Component = ""
		context.Namespace = namespace
		context.Context = ctx
		deployment, err = api_utils.EvaluateDeployment(*context)
	}

	if err != nil {
		if remove {
			log.InfofCtx(ctx, " M (SolutionVersion): skipped failure to evaluate deployment spec: %+v", err)
		} else {
			summary.SummaryMessage = "failed to evaluate deployment spec: " + err.Error()
			log.ErrorfCtx(ctx, " M (SolutionVersion): failed to evaluate deployment spec: %+v", err)
			return summary, err
		}
	}

	previousDesiredState := s.GetDeploymentState(ctx, deployment.Instance.ObjectMeta.Name, namespace)

	var currentDesiredState, currentState model.DeploymentState
	currentDesiredState, err = NewDeploymentState(deployment)
	if err != nil {
		summary.SummaryMessage = "failed to create target manager state from deployment spec: " + err.Error()
		log.ErrorfCtx(ctx, " M (SolutionVersion): failed to create target manager state from deployment spec: %+v", err)
		return summary, err
	}
	currentState, _, err = s.Get(ctx, deployment, targetName)
	if err != nil {
		summary.SummaryMessage = "failed to get current state: " + err.Error()
		log.ErrorfCtx(ctx, " M (SolutionVersion): failed to get current state: %+v", err)
		return summary, err
	}
	desiredState := currentDesiredState
	if previousDesiredState != nil {
		desiredState = MergeDeploymentStates(&previousDesiredState.State, currentDesiredState)
	}

	if remove {
		desiredState.MarkRemoveAll()
	}

	mergedState := MergeDeploymentStates(&currentState, desiredState)
	var plan model.DeploymentPlan
	plan, err = PlanForDeployment(deployment, mergedState)
	if err != nil {
		summary.SummaryMessage = "failed to plan for deployment: " + err.Error()
		log.ErrorfCtx(ctx, " M (SolutionVersion): failed to plan for deployment: %+v", err)
		return summary, err
	}

	col := api_utils.MergeCollection(deployment.SolutionVersion.Spec.Metadata, deployment.Instance.Spec.Metadata)
	dep := deployment
	dep.Instance.Spec.Metadata = col
	someStepsRan := false

	targetResult := make(map[string]int)

	summary.PlannedDeployment = 0
	for _, step := range plan.Steps {
		summary.PlannedDeployment += len(step.Components)
	}
	summary.CurrentDeployed = 0
	err = s.saveSummaryProgress(ctx, deployment.Instance.ObjectMeta.Name, summaryId, deployment.Generation, deployment.Hash, summary, namespace)
	if err != nil {
		log.ErrorfCtx(ctx, " M (SolutionVersion): failed to save summary progress: %+v", err)
		return summary, err
	}
	log.DebugfCtx(ctx, " M (SolutionVersion): reconcile save summary progress: start deploy, total %v deployments", summary.PlannedDeployment)
	// DO NOT REMOVE THIS COMMENT
	// gofail: var beforeProviders string

	plannedCount := 0
	planSuccessCount := 0
	for _, step := range plan.Steps {
		log.DebugfCtx(ctx, " M (SolutionVersion): processing step with Role %s on target %s", step.Role, step.Target)
		for _, component := range step.Components {
			log.DebugfCtx(ctx, " M (SolutionVersion): processing component %s with action %s", component.Component.Name, component.Action)
		}
		if s.IsTarget && !api_utils.ContainsString(s.TargetNames, step.Target) {
			continue
		}

		if targetName != "" && targetName != step.Target {
			continue
		}

		plannedCount++

		dep.ActiveTarget = step.Target
		agent := findAgentFromDeploymentState(mergedState, step.Target)
		if agent != "" {
			col[ENV_NAME] = agent
		} else {
			delete(col, ENV_NAME)
		}
		var override tgt.ITargetProvider
		role := step.Role
		if role == "container" {
			role = "instance"
		}
		if v, ok := s.TargetProviders[role]; ok {
			override = v
		}
		var provider providers.IProvider
		if override == nil {
			targetSpec := s.getTargetStateForStep(step, deployment, previousDesiredState)
			provider, err = sp.CreateProviderForTargetRole(s.Context, step.Role, targetSpec, override)
			if err != nil {
				summary.SummaryMessage = "failed to create provider:" + err.Error()
				log.ErrorfCtx(ctx, " M (SolutionVersion): failed to create provider: %+v", err)
				return summary, err
			}
		} else {
			provider = override
		}
		var stepError error
		var componentResults = make(map[string]model.ComponentResultSpec)
		if previousDesiredState != nil {
			testState := MergeDeploymentStates(&previousDesiredState.State, currentState)
			if s.canSkipStep(ctx, step, step.Target, provider.(tgt.ITargetProvider), previousDesiredState.State.Components, testState) {
				summary.UpdateTargetResult(step.Target, model.TargetResultSpec{Status: "OK", Message: "", ComponentResults: componentResults})
				log.InfofCtx(ctx, " M (SolutionVersion): skipping step with role %s on target %s", step.Role, step.Target)
				targetResult[step.Target] = 1
				planSuccessCount++
				summary.CurrentDeployed += len(step.Components)
				continue
			}
		}
		log.DebugfCtx(ctx, " M (SolutionVersion): applying step with Role %s on target %s", step.Role, step.Target)
		someStepsRan = true
		retryCount := 1
		//TODO: set to 1 for now. Although retrying can help to handle transient errors, in more cases
		// an error condition can't be resolved quickly.

		// for _, component := range step.Components {
		// 	for k, v := range component.Component.Properties {
		// 		if strV, ok := v.(string); ok {
		// 			parser := api_utils.NewParser(strV)
		// 			eCtx := s.VendorContext.EvaluationContext.Clone()
		// 			eCtx.DeploymentSpec = deployment
		// 			eCtx.Component = component.Component.Name
		// 			val, err := parser.Eval(*eCtx)
		// 			if err == nil {
		// 				component.Component.Properties[k] = val
		// 			} else {
		// 				log.ErrorfCtx(ctx, " M (SolutionVersion): failed to evaluate property: %+v", err)
		// 				summary.SummaryMessage = fmt.Sprintf("failed to evaluate property '%s' on component '%s: %s", k, component.Component.Name, err.Error())
		// 				s.saveSummary(ctx, deployment, summary)
		// 				return summary, err
		// 			}
		// 		}
		// 	}
		// }

		defaultScope := deployment.Instance.Spec.Scope
		// ensure to restore the original scope defined in instance in case the scope is changed during the deployment
		defer func() {
			deployment.Instance.Spec.Scope = defaultScope
		}()
		for i := 0; i < retryCount; i++ {
			deployment.Instance.Spec.Scope = getCurrentApplicationScope(ctx, deployment.Instance, deployment.Targets[step.Target])
			componentResults, stepError = (provider.(tgt.ITargetProvider)).Apply(ctx, dep, step, deployment.IsDryRun)
			if stepError == nil {
				targetResult[step.Target] = 1
				summary.AllAssignedDeployed = plannedCount == planSuccessCount
				summary.UpdateTargetResult(step.Target, model.TargetResultSpec{Status: "OK", Message: "", ComponentResults: componentResults})
				err = s.saveSummaryProgress(ctx, deployment.Instance.ObjectMeta.Name, summaryId, deployment.Generation, deployment.Hash, summary, namespace)
				if err != nil {
					log.ErrorfCtx(ctx, " M (SolutionVersion): failed to save summary progress: %+v", err)
					return summary, err
				}
				break
			} else {
				targetResult[step.Target] = 0
				summary.AllAssignedDeployed = false
				targetResultStatus := fmt.Sprintf("%s Failed", deploymentType)
				targetResultMessage := fmt.Sprintf("An error occurred in %s, err: %s", deploymentType, stepError.Error())
				summary.UpdateTargetResult(step.Target, model.TargetResultSpec{Status: targetResultStatus, Message: targetResultMessage, ComponentResults: componentResults}) // TODO: this keeps only the last error on the target
				time.Sleep(5 * time.Second)                                                                                                                                   //TODO: make this configurable?
			}
			deployment.Instance.Spec.Scope = defaultScope
		}
		if stepError != nil {
			log.ErrorfCtx(ctx, " M (SolutionVersion): failed to execute deployment step: %+v", stepError)

			successCount := 0
			for _, v := range targetResult {
				successCount += v
			}
			deployedCount := 0
			for _, ret := range componentResults {
				if (!remove && ret.Status == v1alpha2.Updated) || (remove && ret.Status == v1alpha2.Deleted) {
					// TODO: need to ensure the status updated correctly on returning from target providers.
					deployedCount += 1
				}
			}
			summary.CurrentDeployed += deployedCount
			if deployment.IsDryRun || deployment.IsInActive {
				summary.SuccessCount = 0
			} else {
				summary.SuccessCount = successCount
			}
			summary.AllAssignedDeployed = plannedCount == planSuccessCount
			err = stepError
			return summary, err
		}
		planSuccessCount++
		summary.CurrentDeployed += len(step.Components)
		err = s.saveSummaryProgress(ctx, deployment.Instance.ObjectMeta.Name, summaryId, deployment.Generation, deployment.Hash, summary, namespace)
		if err != nil {
			log.ErrorfCtx(ctx, " M (SolutionVersion): failed to save summary progress: %+v", err)
			return summary, err
		}
		log.DebugfCtx(ctx, " M (SolutionVersion): reconcile save summary progress: current deployed %v out of total %v deployments", summary.CurrentDeployed, summary.PlannedDeployment)
	}

	mergedState.ClearAllRemoved()

	// DO NOT REMOVE THIS COMMENT
	// gofail: var beforeDeploymentError string

	if !deployment.IsDryRun {
		if len(mergedState.TargetComponent) == 0 && remove {
			log.DebugfCtx(ctx, " M (SolutionVersion): no assigned components to manage, deleting state")
			s.DeleteDeploymentState(ctx, deployment.Instance.ObjectMeta.Name, namespace)
		} else {
			s.UpsertDeploymentState(ctx, deployment.Instance.ObjectMeta.Name, namespace, deployment, mergedState)
		}
	}

	// DO NOT REMOVE THIS COMMENT
	// gofail: var afterDeploymentError string

	successCount := 0
	for _, v := range targetResult {
		successCount += v
	}
	summary.SuccessCount = successCount
	summary.AllAssignedDeployed = plannedCount == planSuccessCount

	summary.Skipped = !someStepsRan

	if deployment.IsDryRun || deployment.IsInActive {
		summary.SuccessCount = 0
	}

	return summary, nil
}

// The deployment spec may have changed, so the previous target is not in the new deployment anymore
func (s *SolutionVersionManager) getTargetStateForStep(step model.DeploymentStep, deployment model.DeploymentSpec, previousDeploymentState *SolutionVersionManagerDeploymentState) model.TargetState {
	//first find the target spec in the deployment
	targetSpec, ok := deployment.Targets[step.Target]
	if !ok {
		if previousDeploymentState != nil {
			targetSpec = previousDeploymentState.Spec.Targets[step.Target]
		}
	}
	return targetSpec
}

func (s *SolutionVersionManager) saveSummary(ctx context.Context, objectName string, summaryId string, generation string, hash string, summary model.SummarySpec, state model.SummaryState, namespace string) error {
	// TODO: delete this state when time expires. This should probably be invoked by the vendor (via GetSummary method, for instance)
	log.DebugfCtx(ctx, " M (SolutionVersion): saving summary, objectName: %s, summaryId: %s, state: %v, namespace: %s, jobid: %s, hash %s, targetCount %d, successCount %d",
		objectName, summaryId, state, namespace, summary.JobID, hash, summary.TargetCount, summary.SuccessCount)
	return s.SummaryManager.UpsertSummary(ctx, fmt.Sprintf("%s-%s", "summary", summaryId), generation, hash, summary, state, namespace)
}

func (s *SolutionVersionManager) saveSummaryProgress(ctx context.Context, objectName string, summaryId string, generation string, hash string, summary model.SummarySpec, namespace string) error {
	return s.saveSummary(ctx, objectName, summaryId, generation, hash, summary, model.SummaryStateRunning, namespace)
}

func (s *SolutionVersionManager) concludeSummary(ctx context.Context, objectName string, summaryId string, generation string, hash string, summary model.SummarySpec, namespace string) error {
	return s.saveSummary(ctx, objectName, summaryId, generation, hash, summary, model.SummaryStateDone, namespace)
}

func (s *SolutionVersionManager) canSkipStep(ctx context.Context, step model.DeploymentStep, target string, provider tgt.ITargetProvider, previousComponents []model.ComponentSpec, currentState model.DeploymentState) bool {

	for _, newCom := range step.Components {
		key := fmt.Sprintf("%s::%s", newCom.Component.Name, target)
		if newCom.Action == model.ComponentDelete {
			for _, c := range previousComponents {
				if c.Name == newCom.Component.Name && currentState.TargetComponent[key] != "" {
					return false // current component still exists, desired is to remove it. The step can't be skipped
				}
			}

		} else {
			found := false
			for _, c := range previousComponents {
				if c.Name == newCom.Component.Name && currentState.TargetComponent[key] != "" && !strings.HasPrefix(currentState.TargetComponent[key], "-") {
					found = true
					rule := provider.GetValidationRule(ctx)
					for _, sc := range currentState.Components {
						if sc.Name == c.Name {
							if rule.IsComponentChanged(c, newCom.Component) || rule.IsComponentChanged(sc, newCom.Component) {
								return false // component has changed, can't skip the step
							}
							break
						}
					}
					break
				}
			}
			if !found {
				return false //current component doesn't exist, desired is to update it. The step can't be skipped
			}
		}
	}
	return true
}
func (s *SolutionVersionManager) Get(ctx context.Context, deployment model.DeploymentSpec, targetName string) (model.DeploymentState, []model.ComponentSpec, error) {
	ctx, span := observability.StartSpan("SolutionVersion Manager", ctx, &map[string]string{
		"method": "Get",
	})
	var err error = nil
	defer observ_utils.CloseSpanWithError(span, &err)
	defer observ_utils.EmitUserDiagnosticsLogs(ctx, &err)
	log.InfofCtx(ctx, " M (SolutionVersion): getting deployment.InstanceName: %s, deployment.SolutionVersionName: %s, targetName: %s",
		deployment.Instance.ObjectMeta.Name,
		deployment.SolutionVersionName,
		targetName)

	ret := model.DeploymentState{}

	var state model.DeploymentState
	state, err = NewDeploymentState(deployment)
	if err != nil {
		log.ErrorfCtx(ctx, " M (SolutionVersion): failed to create manager state for deployment: %+v", err)
		return ret, nil, err
	}
	var plan model.DeploymentPlan
	plan, err = PlanForDeployment(deployment, state)
	if err != nil {
		log.ErrorfCtx(ctx, " M (SolutionVersion): failed to plan for deployment: %+v", err)
		return ret, nil, err
	}
	ret = state
	ret.TargetComponent = make(map[string]string)
	retComponents := make([]model.ComponentSpec, 0)
	defaultScope := deployment.Instance.Spec.Scope

	for _, step := range plan.Steps {
		if s.IsTarget && !api_utils.ContainsString(s.TargetNames, step.Target) {
			continue
		}
		if targetName != "" && targetName != step.Target {
			continue
		}

		deployment.ActiveTarget = step.Target
		deployment.Instance.Spec.Scope = getCurrentApplicationScope(ctx, deployment.Instance, deployment.Targets[step.Target])

		var override tgt.ITargetProvider
		role := step.Role
		if role == "container" {
			role = "instance"
		}
		if v, ok := s.TargetProviders[role]; ok {
			override = v
		}
		var provider providers.IProvider

		if override == nil {
			provider, err = sp.CreateProviderForTargetRole(s.Context, step.Role, deployment.Targets[step.Target], override)
			if err != nil {
				log.ErrorfCtx(ctx, " M (SolutionVersion): failed to create provider: %+v", err)
				return ret, nil, err
			}
		} else {
			provider = override
		}
		var components []model.ComponentSpec
		components, err = (provider.(tgt.ITargetProvider)).Get(ctx, deployment, step.Components)

		if err != nil {
			log.WarnfCtx(ctx, " M (SolutionVersion): failed to get components: %+v", err)
			return ret, nil, err
		}
		for _, c := range components {
			key := fmt.Sprintf("%s::%s", c.Name, step.Target)
			role := c.Type
			if role == "" {
				role = "container"
			}
			ret.TargetComponent[key] = role
			found := false
			for _, rc := range retComponents {
				if rc.Name == c.Name {
					found = true
					break
				}
			}
			if !found {
				retComponents = append(retComponents, c)
			}
		}
		deployment.Instance.Spec.Scope = defaultScope
	}
	ret.Components = retComponents
	return ret, retComponents, nil
}
func (s *SolutionVersionManager) Enabled() bool {
	return s.Config.Properties["poll.enabled"] == "true"
}
func (s *SolutionVersionManager) Poll() []error {
	log.InfofCtx(context.Background(), " M (SolutionVersion): Poll() called, pollEnabled=%s, currentUrl=%s, isTarget=%v, targetNames=%v",
		s.Config.Properties["poll.enabled"], s.Context.SiteInfo.CurrentSite.BaseUrl, s.IsTarget, s.TargetNames)
	if s.Config.Properties["poll.enabled"] == "true" && s.Context.SiteInfo.CurrentSite.BaseUrl != "" && s.IsTarget {
		log.InfofCtx(context.Background(), " M (SolutionVersion): conditions met, starting to process %d targets", len(s.TargetNames))
		for _, target := range s.TargetNames {
			namespace := s.TargetNamespace
			catalogversions, err := s.ApiClientHttp.GetCatalogVersionsWithFilter(context.Background(), "", "label", "staged_target="+target,
				s.Context.SiteInfo.CurrentSite.Username,
				s.Context.SiteInfo.CurrentSite.Password)
			if err != nil {
				return []error{err}
			}
			for _, c := range catalogversions {
				namespace = c.ObjectMeta.Namespace
				if vs, ok := c.Spec.Properties["deployment"]; ok {
					deployment := model.DeploymentSpec{}
					jData, _ := json.Marshal(vs)
					err = json.Unmarshal(jData, &deployment)
					if err != nil {
						return []error{err}
					}
					isRemove := false
					if v, ok := c.Spec.Properties["staged"]; ok {
						if vd, ok := v.(map[string]interface{}); ok {
							if v, ok := vd["removed-components"]; ok && v != nil {
								if len(v.([]interface{})) > 0 {
									isRemove = true
								}
							}
						}
					}
					_, err := s.Reconcile(context.Background(), deployment, isRemove, c.ObjectMeta.Namespace, target)
					if err != nil {
						return []error{err}
					}
					_, components, err := s.Get(context.Background(), deployment, target)
					if err != nil {
						return []error{err}
					}
					err = s.ApiClientHttp.ReportCatalogVersions(context.Background(),
						deployment.Instance.ObjectMeta.Name+"-"+target,
						components,
						s.Context.SiteInfo.CurrentSite.Username,
						s.Context.SiteInfo.CurrentSite.Password)
					if err != nil {
						return []error{err}
					}
				}
			}
			// Report target status on every poll cycle regardless of whether catalogversions are staged
			targetReportErr := s.ApiClientHttp.ReportTargetStatus(context.Background(),
				target,
				namespace,
				map[string]string{
					"agent.status":     "online",
					"agent.lastReport": time.Now().UTC().Format(time.RFC3339),
				},
				s.Context.SiteInfo.CurrentSite.Username,
				s.Context.SiteInfo.CurrentSite.Password)
			if targetReportErr != nil {
				log.WarnfCtx(context.Background(), " M (SolutionVersion): failed to report target status for target %s: %v", target, targetReportErr)
			} else {
				log.InfofCtx(context.Background(), " M (SolutionVersion): successfully reported target status for target %s in namespace %s", target, namespace)
			}
		}
	}
	return nil
}
func (s *SolutionVersionManager) Reconcil() []error {
	return nil
}

func getCurrentApplicationScope(ctx context.Context, instance model.InstanceState, target model.TargetState) string {
	log.InfofCtx(ctx, " M (SolutionVersion): getting current application scope, instance scope: %s, target application scope: %s", instance.Spec.Scope, target.Spec.SolutionVersionScope)
	if instance.Spec.Scope == "" {
		if target.Spec.SolutionVersionScope == "" {
			return "default"
		}
		return target.Spec.SolutionVersionScope
	}
	if target.Spec.SolutionVersionScope != "" && target.Spec.SolutionVersionScope != instance.Spec.Scope {
		message := fmt.Sprintf(" M (SolutionVersion): target application scope: %s is inconsistent with instance scope: %s", target.Spec.SolutionVersionScope, instance.Spec.Scope)
		log.WarnCtx(ctx, message)
		observ_utils.EmitUserAuditsLogs(ctx, "%s", message)
	}
	return instance.Spec.Scope
}

func findAgentFromDeploymentState(state model.DeploymentState, targetName string) string {
	for _, targetDes := range state.Targets {
		if targetName == targetDes.Name {
			for _, c := range targetDes.Spec.Components {
				if v, ok := c.Properties[model.ContainerImage]; ok {
					if strings.Contains(fmt.Sprintf("%v", v), SYMPHONY_AGENT) {
						return c.Name
					}
				}
			}
		}
	}
	return ""
}
func sortByDepedencies(components []model.ComponentSpec) ([]model.ComponentSpec, error) {
	size := len(components)
	inDegrees := make([]int, size)
	queue := make([]int, 0)
	for i, c := range components {
		inDegrees[i] = len(c.Dependencies)
		if inDegrees[i] == 0 {
			queue = append(queue, i)
		}
	}
	ret := make([]model.ComponentSpec, 0)
	for len(queue) > 0 {
		ret = append(ret, components[queue[0]])
		queue = queue[1:]
		for i, c := range components {
			found := false
			for _, d := range c.Dependencies {
				if d == ret[len(ret)-1].Name {
					found = true
					break
				}
			}
			if found {
				inDegrees[i] -= 1
				if inDegrees[i] == 0 {
					queue = append(queue, i)
				}
			}
		}
	}
	if len(ret) != size {
		return nil, errors.New("circular dependencies or unresolved dependencies detected in components")
	}
	return ret, nil
}
