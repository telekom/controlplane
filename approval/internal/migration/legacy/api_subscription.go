// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package legacy

import (
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	"github.com/telekom/controlplane/common/pkg/config"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/common/pkg/util/labelutil"
)

const applicationKind = "Application"

// EnvironmentMapping must be configured explicitly; environment names and
// namespaces cannot be inferred from examples in different clusters.
type EnvironmentMapping struct {
	SourceEnvironment string
	SourceNamespace   string
	TargetEnvironment string
	TargetNamespace   string
}

// APISubscriptionCandidate is a lookup hint, not proof that the target matches.
// The caller must independently verify the live target, approval, requester,
// environment, UIDs and uniqueness before using this candidate for migration.
type APISubscriptionCandidate struct {
	SourceUID             types.UID
	SourceResourceVersion string
	TargetEnvironment     string
	Target                types.NamespacedName
	Approval              types.NamespacedName
	BasePath              string
	RequesterApplication  string
	RequesterTeam         string
	DeciderApplication    string
	DeciderTeam           string
}

func validateSourceIdentity(source *unstructured.Unstructured, mapping EnvironmentMapping) error {
	if source == nil {
		return fmt.Errorf("legacy approval is missing")
	}
	if mapping.SourceEnvironment == "" || mapping.SourceNamespace == "" || mapping.TargetEnvironment == "" || mapping.TargetNamespace == "" {
		return fmt.Errorf("source and target environments and namespaces must be configured")
	}
	if source.GetAPIVersion() != "acp.ei.telekom.de/v1" || source.GetKind() != "Approval" {
		return fmt.Errorf("unexpected legacy approval type %s/%s", source.GetAPIVersion(), source.GetKind())
	}
	if source.GetNamespace() != mapping.SourceNamespace || source.GetUID() == "" || source.GetResourceVersion() == "" ||
		source.GetDeletionTimestamp() != nil {
		return fmt.Errorf("legacy approval namespace or identity is invalid")
	}
	return nil
}

// FindAPISubscriptionCandidate derives a lookup hint from the legacy approval's
// explicit base path and requester, rather than splitting a normalized name.
// Only the observed unshortened naming pattern is supported.
func FindAPISubscriptionCandidate(source *unstructured.Unstructured, mapping EnvironmentMapping) (APISubscriptionCandidate, error) {
	var candidate APISubscriptionCandidate
	if err := validateSourceIdentity(source, mapping); err != nil {
		return candidate, err
	}

	read := func(path ...string) (string, error) {
		value, found, err := unstructured.NestedString(source.Object, path...)
		if err != nil {
			return "", fmt.Errorf("reading legacy approval %s: %w", strings.Join(path, "."), err)
		}
		if !found || value == "" {
			return "", fmt.Errorf("legacy approval %s is missing", strings.Join(path, "."))
		}
		return value, nil
	}
	var environment, resourceAPIVersion, resourceKind, resourceNamespace, resourceName string
	var approvalResourceKind, action, basePath, requesterKind, application, hub, team string
	var deciderKind, deciderApplication, deciderHub, deciderTeam string
	for _, field := range []struct {
		path  []string
		value *string
	}{
		{[]string{"spec", "environment"}, &environment},
		{[]string{"spec", "resource", "apiVersion"}, &resourceAPIVersion},
		{[]string{"spec", "resource", "kind"}, &resourceKind},
		{[]string{"spec", "resource", "namespace"}, &resourceNamespace},
		{[]string{"spec", "resource", "name"}, &resourceName},
		{[]string{"spec", "resourceKind"}, &approvalResourceKind},
		{[]string{"spec", "resourceAction"}, &action},
		{[]string{"spec", "resourceLabel"}, &basePath},
		{[]string{"spec", "requester", "resourceKind"}, &requesterKind},
		{[]string{"spec", "requester", "resourceId"}, &application},
		{[]string{"spec", "requester", "hub"}, &hub},
		{[]string{"spec", "requester", "team"}, &team},
		{[]string{"spec", "decider", "resourceKind"}, &deciderKind},
		{[]string{"spec", "decider", "resourceId"}, &deciderApplication},
		{[]string{"spec", "decider", "hub"}, &deciderHub},
		{[]string{"spec", "decider", "team"}, &deciderTeam},
	} {
		value, err := read(field.path...)
		if err != nil {
			return candidate, err
		}
		*field.value = value
	}
	if environment != mapping.SourceEnvironment || resourceAPIVersion != "acp.ei.telekom.de/v1" ||
		resourceKind != "ApiSubscription" || resourceNamespace != mapping.SourceNamespace ||
		approvalResourceKind != "API" || action != "subscription" || requesterKind != applicationKind || deciderKind != applicationKind {
		return candidate, fmt.Errorf("legacy approval does not identify a supported API subscription")
	}
	normalizedPath := labelutil.NormalizeValue(basePath)
	if normalizedPath == "" {
		return candidate, fmt.Errorf("legacy API base path cannot form a subscription name")
	}
	legacyName := labelutil.NormalizeValue(normalizedPath + "--" + application)
	targetName := labelutil.NormalizeValue(application + "--" + normalizedPath)
	if len(legacyName) > labelutil.MaxNameLength || len("apisubscription--"+targetName) > labelutil.MaxNameLength {
		return candidate, fmt.Errorf("shortened API subscription names require independent matching")
	}
	if resourceName != legacyName {
		return candidate, fmt.Errorf("legacy API subscription name does not match its requester and base path")
	}

	return APISubscriptionCandidate{
		SourceUID:             source.GetUID(),
		SourceResourceVersion: source.GetResourceVersion(),
		TargetEnvironment:     mapping.TargetEnvironment,
		Target:                types.NamespacedName{Namespace: mapping.TargetNamespace, Name: targetName},
		Approval:              types.NamespacedName{Namespace: mapping.TargetNamespace, Name: approvalv1.ApprovalName("ApiSubscription", targetName)},
		BasePath:              basePath,
		RequesterApplication:  application,
		RequesterTeam:         hub + "--" + team,
		DeciderApplication:    deciderApplication,
		DeciderTeam:           deciderHub + "--" + deciderTeam,
	}, nil
}

// VerifyAPISubscriptionCandidate checks an existing approval and its live target
// against a candidate. It does not authorize replay: callers must still check
// intent, history, uniqueness, source freshness and concurrent changes before writing.
func VerifyAPISubscriptionCandidate(candidate *APISubscriptionCandidate, approval *approvalv1.Approval, target *unstructured.Unstructured) error {
	if candidate == nil || approval == nil || target == nil {
		return fmt.Errorf("candidate, target approval or subscription is missing")
	}
	if err := validateAPISubscriptionCandidate(candidate); err != nil {
		return err
	}
	if approval.Namespace != candidate.Approval.Namespace || approval.Name != candidate.Approval.Name ||
		approval.UID == "" || approval.ResourceVersion == "" || approval.DeletionTimestamp != nil ||
		target.GetNamespace() != candidate.Target.Namespace || target.GetName() != candidate.Target.Name ||
		target.GetUID() == "" || target.GetResourceVersion() == "" || target.GetDeletionTimestamp() != nil {
		return fmt.Errorf("target approval or subscription identity does not match candidate")
	}
	if approval.Labels[config.EnvironmentLabelKey] != candidate.TargetEnvironment ||
		target.GetLabels()[config.EnvironmentLabelKey] != candidate.TargetEnvironment {
		return fmt.Errorf("target approval or subscription environment does not match candidate")
	}
	if err := verifyAPISubscriptionOwner(approval, target); err != nil {
		return err
	}
	return verifyAPISubscriptionParties(candidate, approval, target)
}

func validateAPISubscriptionCandidate(candidate *APISubscriptionCandidate) error {
	if candidate.SourceUID == "" || candidate.SourceResourceVersion == "" || candidate.TargetEnvironment == "" ||
		candidate.Target.Namespace == "" || candidate.Target.Name == "" ||
		candidate.Approval.Namespace != candidate.Target.Namespace ||
		candidate.Approval.Name != approvalv1.ApprovalName("ApiSubscription", candidate.Target.Name) {
		return fmt.Errorf("candidate identity or target environment is invalid")
	}
	return nil
}

func verifyAPISubscriptionOwner(approval *approvalv1.Approval, target *unstructured.Unstructured) error {
	if target.GetAPIVersion() != "api.cp.ei.telekom.de/v1" || target.GetKind() != "ApiSubscription" ||
		approval.Spec.Target.APIVersion != target.GetAPIVersion() || approval.Spec.Target.Kind != target.GetKind() ||
		approval.Spec.Target.Namespace != target.GetNamespace() || approval.Spec.Target.Name != target.GetName() ||
		approval.Spec.Target.UID != target.GetUID() || approval.Spec.ApprovalKey != "" || approval.Spec.Action != "subscribe" {
		return fmt.Errorf("approval target does not identify the live API subscription")
	}
	owner := metav1.GetControllerOfNoCopy(approval)
	if owner == nil || owner.APIVersion != target.GetAPIVersion() || owner.Kind != target.GetKind() ||
		owner.Name != target.GetName() || owner.UID != target.GetUID() {
		return fmt.Errorf("approval controller owner does not identify the live API subscription")
	}
	return nil
}

func matchesApplication(ref *ctypes.TypedObjectRef, expected string) bool {
	return ref != nil && ref.APIVersion == "application.cp.ei.telekom.de/v1" &&
		ref.Kind == applicationKind && ref.Name == expected && ref.Namespace != "" && ref.UID != ""
}

func verifyAPISubscriptionParties(candidate *APISubscriptionCandidate, approval *approvalv1.Approval, target *unstructured.Unstructured) error {
	requester, decider := approval.Spec.Requester, approval.Spec.Decider
	if requester.TeamName != candidate.RequesterTeam || !matchesApplication(requester.ApplicationRef, candidate.RequesterApplication) {
		return fmt.Errorf("approval requester does not match legacy requester")
	}
	if decider.TeamName != candidate.DeciderTeam || !matchesApplication(decider.ApplicationRef, candidate.DeciderApplication) {
		return fmt.Errorf("approval decider does not match legacy decider")
	}
	properties, err := requester.GetProperties()
	if err != nil {
		return fmt.Errorf("reading approval requester properties: %w", err)
	}
	if candidate.BasePath == "" || properties["basePath"] != candidate.BasePath {
		return fmt.Errorf("approval API base path does not match legacy approval")
	}
	basePath, found, err := unstructured.NestedString(target.Object, "spec", "apiBasePath")
	if err != nil || !found || basePath != candidate.BasePath {
		return fmt.Errorf("subscription API base path does not match legacy approval")
	}
	for field, expected := range map[string]string{
		"name": requester.ApplicationRef.Name, "namespace": requester.ApplicationRef.Namespace,
		"uid": string(requester.ApplicationRef.UID),
	} {
		value, found, err := unstructured.NestedString(target.Object, "spec", "requestor", "application", field)
		if err != nil || !found || value != expected {
			return fmt.Errorf("subscription requester application %s does not match approval", field)
		}
	}
	return nil
}
