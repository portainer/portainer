//go:build swagger

// The management handler dispatches multiple methods through the same functions.
// Swag needs one declaration per operation to give each method a distinct
// request schema, response and operation ID. This file is documentation only.
package stacksecrets

import (
	"github.com/portainer/portainer/api/dataservices/stacksecret"
	"github.com/portainer/portainer/api/stacksecrets"
)

type createSecretRequest struct {
	AccessControl *stacksecret.AccessControl `json:"accessControl,omitempty"`
	Reference     string                     `json:"reference" validate:"required" example:"secret://local/apps/DB_PASSWORD"`
	// Write-only UTF-8 value, 1 to 65536 bytes.
	Value string `json:"value" validate:"required" format:"password"`
}

type rotateSecretRequest struct {
	Reference string `json:"reference" validate:"required"`
	// Provide a new value or, for administrators, accessControl without a value to keep the current version.
	Value         string                     `json:"value,omitempty" format:"password"`
	AccessControl *stacksecret.AccessControl `json:"accessControl,omitempty"`
	// Current version returned by the secret list.
	Version uint64 `json:"version" validate:"required" minimum:"1" example:"2"`
}

type removeSecretRequest struct {
	Reference string `json:"reference" validate:"required" example:"secret://local/apps/DB_PASSWORD"`
	Version   uint64 `json:"version" validate:"required" minimum:"1" example:"2"`
}

type providerRequest struct {
	Revision uint64                  `json:"revision" validate:"required" example:"0"`
	Provider stacksecrets.Definition `json:"provider" validate:"required"`
	// Write-only Vault token or Infisical client secret. Omit for Portainer.
	Credential string `json:"credential,omitempty" format:"password"`
}

type removeProviderRequest struct {
	Revision uint64 `json:"revision" validate:"required" example:"2"`
	Provider struct {
		Name string `json:"name" validate:"required" example:"production"`
	} `json:"provider" validate:"required"`
}

type grantRequest struct {
	Revision uint64              `json:"revision" validate:"required" example:"1"`
	Grant    stacksecrets.Access `json:"grant" validate:"required"`
}

type revokeRequest struct {
	Revision uint64                `json:"revision" validate:"required" example:"1"`
	Grant    *stacksecrets.Access  `json:"grant,omitempty"`
	Grants   []stacksecrets.Access `json:"grants,omitempty"`
}

type testReadRequest struct {
	Source string `json:"source" validate:"required" example:"secret://local/apps/DB_PASSWORD"`
}

// @id StackSecretList
// @summary List local secrets
// @description Returns Portainer provider names, unversioned references, current versions and Unix update times. External providers manage their own values.
// @description **Access policy**: authenticated, subject to provider and secret ownership
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @produce json
// @success 200 {object} secretInventory "Metadata only"
// @failure 401 "Authentication required"
// @failure 403 "Access denied"
// @failure 500 "Storage operation failed"
// @router /stack-secrets [get]
func documentList() {}

// @id StackSecretCreate
// @summary Create a local secret
// @description Use an unversioned reference for a configured Portainer provider. Save the returned version for the next update.
// @description **Access policy**: authenticated, subject to provider and secret ownership
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @accept json
// @param body body createSecretRequest true "Request"
// @produce json
// @success 200 {object} stacksecret.Metadata "Metadata only"
// @failure 400 "Invalid request, unknown provider or disabled configuration"
// @failure 401 "Authentication required"
// @failure 403 "Access denied"
// @failure 409 "Version or revision conflict, duplicate or missing entry"
// @failure 500 "Storage operation failed"
// @router /stack-secrets [post]
func documentCreate() {}

// @id StackSecretRotate
// @summary Rotate or change ownership of a local secret
// @description Supply the current version and a new value. Administrators may send accessControl alone with the reference and version to change ownership without rotating. The next unpinned startup uses the new value. Previously pinned versions remain readable.
// @description **Access policy**: authenticated, subject to provider and secret ownership
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @accept json
// @param body body rotateSecretRequest true "Request"
// @produce json
// @success 200 {object} stacksecret.Metadata "Metadata only"
// @failure 400 "Invalid request, unknown provider or disabled configuration"
// @failure 401 "Authentication required"
// @failure 403 "Access denied"
// @failure 409 "Version or revision conflict, duplicate or missing entry"
// @failure 500 "Storage operation failed"
// @router /stack-secrets [put]
func documentRotate() {}

// @id StackSecretDelete
// @summary Remove all versions of a local secret
// @description Send the current version. Unversioned grants remain active if the name is reused.
// @description **Access policy**: authenticated, subject to provider and secret ownership
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @accept json
// @param body body removeSecretRequest true "Request"
// @success 204 "Success"
// @failure 400 "Invalid request, unknown provider or disabled configuration"
// @failure 401 "Authentication required"
// @failure 403 "Access denied"
// @failure 409 "Version or revision conflict, duplicate or missing entry"
// @failure 500 "Storage operation failed"
// @router /stack-secrets [delete]
func documentDelete() {}

// @id StackSecretProviderList
// @summary List secret providers and service grants
// @description Returns the catalog revision, managed providers and grants, plus read-only server definitions and grants. Enabled indicates whether managed changes are available.
// @description **Access policy**: authenticated, subject to provider and secret ownership
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @produce json
// @success 200 {object} stacksecrets.Inventory "Metadata only"
// @failure 401 "Authentication required"
// @failure 403 "Access denied"
// @router /stack-secrets/providers [get]
func documentProviderList() {}

// @id StackSecretProviderCreate
// @summary Register a managed secret provider
// @description Supply the current catalog revision and a unique provider name. Portainer needs no credential. Vault needs a token. Infisical needs a client secret.
// @description **Access policy**: administrator
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @accept json
// @param body body providerRequest true "Request"
// @success 204 "Success"
// @failure 400 "Invalid request, unknown provider or disabled configuration"
// @failure 401 "Authentication required"
// @failure 403 "Administrator access required"
// @failure 409 "Version or revision conflict, duplicate or missing entry"
// @failure 500 "Storage operation failed"
// @router /stack-secrets/providers [post]
func documentProviderCreate() {}

// @id StackSecretProviderUpdate
// @summary Update a managed secret provider
// @description Send the full definition with the same name and type. Omit the credential to retain it unless the URL, CA or client ID changes.
// @description **Access policy**: administrator
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @accept json
// @param body body providerRequest true "Request"
// @success 204 "Success"
// @failure 400 "Invalid request, unknown provider or disabled configuration"
// @failure 401 "Authentication required"
// @failure 403 "Administrator access required"
// @failure 409 "Version or revision conflict, duplicate or missing entry"
// @failure 500 "Storage operation failed"
// @router /stack-secrets/providers [put]
func documentProviderUpdate() {}

// @id StackSecretProviderDelete
// @summary Remove a managed secret provider
// @description Remove its service grants and local secrets first. External values stay in the external system.
// @description **Access policy**: administrator
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @accept json
// @param body body removeProviderRequest true "Request"
// @success 204 "Success"
// @failure 400 "Invalid request, unknown provider or disabled configuration"
// @failure 401 "Authentication required"
// @failure 403 "Administrator access required"
// @failure 409 "Version or revision conflict, duplicate or missing entry"
// @failure 422 "Provider still has grants or local secrets"
// @failure 500 "Storage operation failed"
// @router /stack-secrets/providers [delete]
func documentProviderDelete() {}

// @id StackSecretGrantCreate
// @summary Grant startup access to a secret
// @description Match Compose service names and secret path segments with * within one stack. Provider and pinned version must match exactly. Only administrators can grant local secret patterns. Startup reads only.
// @description **Access policy**: authenticated, subject to provider and secret ownership and Compose stack management permissions
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @accept json
// @param body body grantRequest true "Request"
// @success 204 "Success"
// @failure 400 "Invalid request, unknown provider or disabled configuration"
// @failure 401 "Authentication required"
// @failure 403 "Access denied"
// @failure 409 "Version or revision conflict, duplicate or missing entry"
// @failure 500 "Storage operation failed"
// @router /stack-secrets/grants [post]
func documentGrantCreate() {}

// @id StackSecretGrantDelete
// @summary Revoke managed startup grants
// @description Send either grant or a nonempty grants array of exact catalog entries. Revocation is atomic. Running processes keep values already delivered.
// @description **Access policy**: authenticated, subject to provider and secret ownership and Compose stack management permissions
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @accept json
// @param body body revokeRequest true "Request"
// @success 204 "Success"
// @failure 400 "Invalid request, unknown provider or disabled configuration"
// @failure 401 "Authentication required"
// @failure 403 "Access denied"
// @failure 409 "Version or revision conflict, duplicate or missing entry"
// @failure 500 "Storage operation failed"
// @router /stack-secrets/grants [delete]
func documentGrantDelete() {}

// @id StackSecretTest
// @summary Check provider read access
// @description Test an exact reference with the provider credentials without returning the value. This does not check a particular service grant.
// @description **Access policy**: authenticated, subject to provider and secret ownership
// @tags stack_secrets
// @security ApiKeyAuth
// @security jwt
// @accept json
// @param body body testReadRequest true "Request"
// @success 204 "Success"
// @failure 400 "Invalid request, unknown provider or disabled configuration"
// @failure 401 "Authentication required"
// @failure 403 "Access denied or provider denied access"
// @failure 404 "Secret or version missing"
// @failure 502 "Provider read failed"
// @router /stack-secrets/test [post]
func documentTest() {}
