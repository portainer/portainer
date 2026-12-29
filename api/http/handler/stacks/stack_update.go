package stacks

import (
	"context"
	"net/http"
	"strconv"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/dataservices/source"
	"github.com/portainer/portainer/api/gitops/workflows"
	httperrors "github.com/portainer/portainer/api/http/errors"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/stacks/deployments"
	"github.com/portainer/portainer/api/stacks/stackutils"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/portainer/portainer/pkg/libhttp/request"
	"github.com/portainer/portainer/pkg/libhttp/response"

	"github.com/pkg/errors"
	"github.com/rs/zerolog/log"
)

type postDeployFunc func(ctx context.Context, err error)

type updateComposeStackPayload struct {
	// New content of the Stack file
	StackFileContent string `example:"version: 3\n services:\n web:\n image:nginx"`
	// A list of environment(endpoint) variables used during stack deployment
	Env []portainer.Pair
	// RepullImageAndRedeploy indicates whether to force repulling images and redeploying the stack
	RepullImageAndRedeploy bool
	// Prune services that are no longer referenced
	Prune bool `example:"true"`

	// Deprecated(2.36): use RepullImageAndRedeploy instead for cleaner responsibility
	// Force a pulling to current image with the original tag though the image is already the latest
	PullImage bool `example:"false"`
}

func (payload *updateComposeStackPayload) Validate(r *http.Request) error {
	if len(payload.StackFileContent) == 0 {
		return errors.New("Invalid stack file content")
	}

	return nil
}

type updateSwarmStackPayload struct {
	// New content of the Stack file
	StackFileContent string `example:"version: 3\n services:\n web:\n image:nginx"`
	// A list of environment(endpoint) variables used during stack deployment
	Env []portainer.Pair
	// Prune services that are no longer referenced
	Prune bool `example:"true"`
	// RepullImageAndRedeploy indicates whether to force repulling images and redeploying the stack
	RepullImageAndRedeploy bool

	// Deprecated(2.36): use RepullImageAndRedeploy instead for cleaner responsibility
	// Force a pulling to current image with the original tag though the image is already the latest
	PullImage bool `example:"false"`
}

func (payload *updateSwarmStackPayload) Validate(r *http.Request) error {
	if len(payload.StackFileContent) == 0 {
		return errors.New("Invalid stack file content")
	}

	return nil
}

// @id StackUpdate
// @summary Update a stack
// @description Update a file-based stack. Installed stacks are saved without deploying.
// @description **Access policy**: authenticated
// @tags stacks
// @security ApiKeyAuth
// @security jwt
// @accept json
// @produce json
// @param id path int true "Stack identifier"
// @param endpointId query int false "Environment(endpoint) identifier the stack belongs to. It can only be used by an administrator to bind a legacy stack that has no environment recorded."
// @param skipDeployment query bool false "Require an installed stack. Reject the save if it has already been deployed."
// @param body body updateSwarmStackPayload true "Stack details"
// @success 200 {object} portainer.Stack "Success"
// @failure 400 "Invalid request"
// @failure 403 "Permission denied"
// @failure 404 "Not found"
// @failure 409 "Conflict"
// @failure 500 "Server error"
// @router /stacks/{id} [put]
func (handler *Handler) stackUpdate(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	stackID, err := request.RetrieveNumericRouteVariableValue(r, "id")
	if err != nil {
		return httperror.BadRequest("Invalid stack identifier route variable", err)
	}

	// This is a work-around for stacks created before Portainer version 1.18.0
	// The EndpointID property is not set on these stacks. The optional EndpointID query parameter
	// can be used to associate a valid environment(endpoint) identifier to the stack.
	endpointID, err := request.RetrieveNumericQueryParameter(r, "endpointId", false)
	if err != nil {
		return httperror.BadRequest("Invalid query parameter: endpointId", err)
	}

	var stack *portainer.Stack
	var reconcileSourceID portainer.SourceID
	var deploymentConfig deployments.StackDeploymentConfiger
	var postDeploy postDeployFunc
	if err := handler.DataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
		preStack, err := tx.Stack().Read(portainer.StackID(stackID))
		if err == nil && preStack.WorkflowID != 0 {
			securityContext, scErr := security.RetrieveRestrictedRequestContext(r)
			if scErr == nil {
				uc := source.NewUserContext(securityContext.User, securityContext.UserMemberships)
				if _, sid, err := loadGitConfigForStack(tx, uc, preStack.WorkflowID, preStack.ID); err == nil {
					reconcileSourceID = sid
				}
			}
		}

		var httpErr *httperror.HandlerError
		stack, deploymentConfig, postDeploy, httpErr = handler.updateStackInTx(tx, r, portainer.StackID(stackID), portainer.EndpointID(endpointID))
		if httpErr != nil {
			return httpErr
		}

		return nil
	}); err != nil {
		return response.TxResponse(w, stack, err)
	}

	if deploymentConfig == nil {
		if postDeploy != nil {
			postDeploy(r.Context(), nil)
		}
		if stack.Status == portainer.StackStatusInstalled {
			if err := handler.SourceScheduler.Reconcile(reconcileSourceID); err != nil {
				log.Warn().Err(err).Msg("source scheduler reconcile failed after stack update")
			}
		}
		return response.JSON(w, stack)
	}

	if stack.Type == portainer.KubernetesStack {
		if httpErr := handler.stackDeployInline(stack, deploymentConfig, postDeploy); httpErr != nil {
			return httpErr
		}

		if err := handler.SourceScheduler.Reconcile(reconcileSourceID); err != nil {
			log.Warn().Err(err).Msg("source scheduler reconcile failed after stack update")
		}
		return response.JSON(w, stack)
	}

	if err := handler.SourceScheduler.Reconcile(reconcileSourceID); err != nil {
		log.Warn().Err(err).Msg("source scheduler reconcile failed after stack update")
	}

	go stackDeploy(handler.DataStore, stack.ID, deploymentConfig, postDeploy)

	return response.JSON(w, stack)
}

func (handler *Handler) updateStackInTx(tx dataservices.DataStoreTx, r *http.Request, stackID portainer.StackID, endpointID portainer.EndpointID) (*portainer.Stack, deployments.StackDeploymentConfiger, postDeployFunc, *httperror.HandlerError) {
	stack, err := tx.Stack().Read(stackID)
	if tx.IsErrObjectNotFound(err) {
		return nil, nil, nil, httperror.NotFound("Unable to find a stack with the specified identifier inside the database", err)
	} else if err != nil {
		return nil, nil, nil, httperror.InternalServerError("Unable to find a stack with the specified identifier inside the database", err)
	}

	securityContext, err := security.RetrieveRestrictedRequestContext(r)
	if err != nil {
		return nil, nil, nil, httperror.InternalServerError("Unable to retrieve info from request context", err)
	}

	resolvedEndpointID, httpErr := resolveStackEndpointID(securityContext, stack, endpointID)
	if httpErr != nil {
		return nil, nil, nil, httpErr
	}
	stack.EndpointID = resolvedEndpointID

	if stack.Status == portainer.StackStatusDeploying {
		return nil, nil, nil, httperror.Conflict(
			"Unable to update stack",
			errors.New("Stack deployment is already in progress"),
		)
	}

	endpoint, err := tx.Endpoint().Endpoint(stack.EndpointID)
	if tx.IsErrObjectNotFound(err) {
		return nil, nil, nil, httperror.NotFound("Unable to find the environment associated to the stack inside the database", err)
	} else if err != nil {
		return nil, nil, nil, httperror.InternalServerError("Unable to find the environment associated to the stack inside the database", err)
	}

	if err := handler.requestBouncer.AuthorizedEndpointOperation(r, endpoint); err != nil {
		return nil, nil, nil, httperror.Forbidden("Permission denied to access environment", err)
	}

	// only check resource control when it is a DockerSwarmStack or a DockerComposeStack
	if stack.Type == portainer.DockerSwarmStack || stack.Type == portainer.DockerComposeStack {
		resourceControl, err := tx.ResourceControl().ResourceControlByResourceIDAndType(stackutils.ResourceControlID(stack.EndpointID, stack.Name), portainer.StackResourceControl)
		if err != nil {
			return nil, nil, nil, httperror.InternalServerError("Unable to retrieve a resource control associated to the stack", err)
		}

		if access, err := handler.userCanAccessStack(securityContext, resourceControl); err != nil {
			return nil, nil, nil, httperror.InternalServerError("Unable to verify user authorizations to validate stack access", err)
		} else if !access {
			return nil, nil, nil, httperror.Forbidden("Access denied to resource", httperrors.ErrResourceAccessDenied)
		}
	}

	if canManage, err := handler.userCanManageStacks(securityContext, endpoint); err != nil {
		return nil, nil, nil, httperror.InternalServerError("Unable to verify user authorizations to validate stack deletion", err)
	} else if !canManage {
		errMsg := "Stack editing is disabled for non-admin users"

		return nil, nil, nil, httperror.Forbidden(errMsg, errors.New(errMsg))
	}

	if r.URL.Query().Get("skipDeployment") == "true" && stack.Status != portainer.StackStatusInstalled {
		return nil, nil, nil, httperror.Conflict("Stack already changed", errors.New("only installed stacks can be saved without deployment"))
	}

	deploymentConfig, postDeploy, httpErr := handler.updateAndDeployStack(tx, r, stack, endpoint)
	if httpErr != nil {
		return nil, nil, nil, httpErr
	}

	user, err := tx.User().Read(securityContext.UserID)
	if err != nil {
		return nil, nil, nil, httperror.BadRequest("Cannot find context user", errors.Wrap(err, "failed to fetch the user"))
	}

	stack.UpdatedBy = user.Username
	stack.UpdateDate = time.Now().Unix()

	userContext := source.NewUserContext(securityContext.User, securityContext.UserMemberships)

	// Only mark the stack Deploying when a deployment will run; a nil
	// deploymentConfig means a settings update, not a redeployment.
	if deploymentConfig != nil {
		stackutils.PrepareStackStatusForDeployment(stack)
	}

	if err := tx.Stack().Update(stack.ID, stack); err != nil {
		return nil, nil, nil, httperror.InternalServerError("Unable to persist the stack changes inside the database", err)
	}

	if err := fillStackGitConfig(tx, userContext, stack); err != nil {
		return nil, nil, nil, httperror.InternalServerError("Unable to load git config for stack", err)
	}

	return stack, deploymentConfig, postDeploy, nil
}

func (handler *Handler) updateAndDeployStack(tx dataservices.DataStoreTx, r *http.Request, stack *portainer.Stack, endpoint *portainer.Endpoint) (deployments.StackDeploymentConfiger, postDeployFunc, *httperror.HandlerError) {
	switch stack.Type {
	case portainer.DockerSwarmStack:
		stack.Name = handler.SwarmStackManager.NormalizeStackName(stack.Name)

		return handler.updateSwarmStack(tx, r, stack, endpoint)
	case portainer.DockerComposeStack:
		stack.Name = handler.ComposeStackManager.NormalizeStackName(stack.Name)

		return handler.updateComposeStack(tx, r, stack, endpoint)
	case portainer.KubernetesStack:
		return handler.updateKubernetesStack(tx, r, stack, endpoint)
	}

	return nil, nil, httperror.InternalServerError("Unsupported stack", errors.Errorf("unsupported stack type: %v", stack.Type))
}

func (handler *Handler) updateComposeStack(tx dataservices.DataStoreTx, r *http.Request, stack *portainer.Stack, endpoint *portainer.Endpoint) (deployments.StackDeploymentConfiger, postDeployFunc, *httperror.HandlerError) {
	// Must not be git based stack. stop the auto update job if there is any
	if stack.AutoUpdate != nil {
		stack.AutoUpdate = nil
	}
	if stack.WorkflowID != 0 {
		stack.FromAppTemplate = true
	}

	var payload updateComposeStackPayload
	if err := request.DecodeAndValidateJSONPayload(r, &payload); err != nil {
		return nil, nil, httperror.BadRequest("Invalid request payload", err)
	}

	payload.RepullImageAndRedeploy = payload.RepullImageAndRedeploy || payload.PullImage
	stack.Env = payload.Env

	if stack.WorkflowID != 0 {
		oldWorkflowID := stack.WorkflowID
		stack.WorkflowID = 0
		if err := workflows.DetachStackArtifact(tx, oldWorkflowID, stack.ID); err != nil {
			return nil, nil, httperror.InternalServerError("Unable to remove git workflow records from database", err)
		}
	}

	stackFolder := strconv.Itoa(int(stack.ID))
	if _, err := handler.FileService.UpdateStoreStackFileFromBytes(stackFolder, stack.EntryPoint, []byte(payload.StackFileContent)); err != nil {
		if rollbackErr := handler.FileService.RollbackStackFile(stackFolder, stack.EntryPoint); rollbackErr != nil {
			log.Warn().Err(rollbackErr).Msg("rollback stack file error")
		}

		return nil, nil, httperror.InternalServerError("Unable to persist updated Compose file on disk", err)
	}

	if stack.Status == portainer.StackStatusInstalled {
		stack.Option = &portainer.StackOption{Prune: payload.Prune}
		return nil, handler.removeBackupAfterSave(stackFolder, stack.EntryPoint), nil
	}

	// Create compose deployment config
	securityContext, err := security.RetrieveRestrictedRequestContext(r)
	if err != nil {
		return nil, nil, httperror.InternalServerError("Unable to retrieve info from request context", err)
	}

	composeDeploymentConfig, err := deployments.CreateComposeStackDeploymentConfigTx(tx, securityContext,
		stack,
		endpoint,
		handler.FileService,
		handler.StackDeployer,
		payload.Prune,
		payload.RepullImageAndRedeploy,
		payload.RepullImageAndRedeploy)
	if err != nil {
		if rollbackErr := handler.FileService.RollbackStackFile(stackFolder, stack.EntryPoint); rollbackErr != nil {
			log.Warn().Err(rollbackErr).Msg("rollback stack file error")
		}

		return nil, nil, httperror.InternalServerError(err.Error(), err)
	}

	if stack.Option != nil {
		stack.Option.Prune = payload.Prune
	} else {
		stack.Option = &portainer.StackOption{
			Prune: payload.Prune,
		}
	}

	postDeploy := func(ctx context.Context, deployErr error) {
		if deployErr != nil {
			if rollbackErr := handler.FileService.RollbackStackFile(stackFolder, stack.EntryPoint); rollbackErr != nil {
				log.Warn().Err(rollbackErr).Msg("rollback stack file error")
			}
			return
		}

		if err := handler.FileService.RemoveStackFileBackup(stackFolder, stack.EntryPoint); err != nil {
			log.Warn().Err(err).Msg("remove stack file backup error")
		}
	}

	return composeDeploymentConfig, postDeploy, nil
}

func (handler *Handler) updateSwarmStack(tx dataservices.DataStoreTx, r *http.Request, stack *portainer.Stack, endpoint *portainer.Endpoint) (deployments.StackDeploymentConfiger, postDeployFunc, *httperror.HandlerError) {
	// Must not be git based stack. stop the auto update job if there is any
	if stack.AutoUpdate != nil {
		stack.AutoUpdate = nil
	}
	if stack.WorkflowID != 0 {
		stack.FromAppTemplate = true
	}

	var payload updateSwarmStackPayload
	if err := request.DecodeAndValidateJSONPayload(r, &payload); err != nil {
		return nil, nil, httperror.BadRequest("Invalid request payload", err)
	}
	payload.RepullImageAndRedeploy = payload.RepullImageAndRedeploy || payload.PullImage
	stack.Env = payload.Env

	if stack.WorkflowID != 0 {
		oldWorkflowID := stack.WorkflowID
		stack.WorkflowID = 0
		if err := workflows.DetachStackArtifact(tx, oldWorkflowID, stack.ID); err != nil {
			return nil, nil, httperror.InternalServerError("Unable to remove git workflow records from database", err)
		}
	}

	stackFolder := strconv.Itoa(int(stack.ID))
	if _, err := handler.FileService.UpdateStoreStackFileFromBytes(stackFolder, stack.EntryPoint, []byte(payload.StackFileContent)); err != nil {
		if rollbackErr := handler.FileService.RollbackStackFile(stackFolder, stack.EntryPoint); rollbackErr != nil {
			log.Warn().Err(rollbackErr).Msg("rollback stack file error")
		}

		return nil, nil, httperror.InternalServerError("Unable to persist updated Compose file on disk", err)
	}

	if stack.Status == portainer.StackStatusInstalled {
		stack.Option = &portainer.StackOption{Prune: payload.Prune}
		return nil, handler.removeBackupAfterSave(stackFolder, stack.EntryPoint), nil
	}

	// Create swarm deployment config
	securityContext, err := security.RetrieveRestrictedRequestContext(r)
	if err != nil {
		return nil, nil, httperror.InternalServerError("Unable to retrieve info from request context", err)
	}

	swarmDeploymentConfig, err := deployments.CreateSwarmStackDeploymentConfigTx(tx, securityContext,
		stack,
		endpoint,
		handler.FileService,
		handler.StackDeployer,
		payload.Prune,
		payload.RepullImageAndRedeploy)
	if err != nil {
		if rollbackErr := handler.FileService.RollbackStackFile(stackFolder, stack.EntryPoint); rollbackErr != nil {
			log.Warn().Err(rollbackErr).Msg("rollback stack file error")
		}

		return nil, nil, httperror.InternalServerError(err.Error(), err)
	}

	if stack.Option != nil {
		stack.Option.Prune = payload.Prune
	} else {
		stack.Option = &portainer.StackOption{
			Prune: payload.Prune,
		}
	}

	return swarmDeploymentConfig, handler.removeBackupAfterSave(stackFolder, stack.EntryPoint), nil
}

func (handler *Handler) removeBackupAfterSave(stackFolder, entryPoint string) postDeployFunc {
	return func(context.Context, error) {
		if err := handler.FileService.RemoveStackFileBackup(stackFolder, entryPoint); err != nil {
			log.Warn().Err(err).Msg("remove stack file backup error")
		}
	}
}

func stackDeploy(dataStore dataservices.DataStore, stackID portainer.StackID, stackDeploymentConfig deployments.StackDeploymentConfiger, postDeploy postDeployFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	shouldUndeploy := false
	if err := dataStore.ViewTx(func(tx dataservices.DataStoreTx) error {
		stack, err := tx.Stack().Read(stackID)
		if err != nil {
			return err
		}

		shouldUndeploy = stack.Status == portainer.StackStatusDeploying && stack.DeploymentStartStatus == portainer.StackStatusError
		return nil
	}); err != nil {
		log.Error().Err(err).
			Int("stack_id", int(stackID)).
			Str("context", "stackDeploy").
			Msg("Failed to determine stack status before async deployment")
		return
	}

	if shouldUndeploy {
		if undeployErr := stackDeploymentConfig.Undeploy(ctx); undeployErr != nil {
			if err := dataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
				stack, err := tx.Stack().Read(stackID)
				if err != nil {
					return err
				}

				stackutils.UpdateStackStatusFromUndeploymentResult(stack, undeployErr)
				return tx.Stack().Update(stack.ID, stack)
			}); err != nil {
				log.Error().Err(err).
					AnErr("undeploy_error", undeployErr).
					Int("stack_id", int(stackID)).
					Str("context", "stackDeploy").
					Msg("Failed to update stack status before async deployment")
				return
			}
		}
	}

	deployErr := stackDeploymentConfig.Deploy(ctx)

	if err := dataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
		stack, err := tx.Stack().Read(stackID)
		if err != nil {
			return err
		}

		stackutils.UpdateStackStatusFromDeploymentResult(stack, deployErr)
		return tx.Stack().Update(stack.ID, stack)
	}); err != nil {
		log.Error().Err(err).
			AnErr("deploy_error", deployErr).
			Int("stack_id", int(stackID)).
			Str("context", "stackDeploy").
			Msg("Failed to update stack status after async deployment")
		return
	}

	if postDeploy != nil {
		postDeploy(ctx, deployErr)
	}
}

// stackDeployInline must be called with no transaction held, and with the stack's status already
// transitioned to Deploying and persisted (see updateStackInTx's Kubernetes branch).
func (handler *Handler) stackDeployInline(stack *portainer.Stack, stackDeploymentConfig deployments.StackDeploymentConfiger, postDeploy postDeployFunc) *httperror.HandlerError {
	deployCtx, cancel := context.WithTimeout(context.Background(), stackutils.InlineDeployTimeout)
	defer cancel()

	if deployErr := stackDeploymentConfig.Deploy(deployCtx); deployErr != nil {
		stackutils.UpdateStackStatusFromDeploymentResult(stack, deployErr)

		if err := handler.DataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
			return tx.Stack().Update(stack.ID, stack)
		}); err != nil {
			log.Error().Err(err).
				AnErr("deploy_error", deployErr).
				Int("stack_id", int(stack.ID)).
				Str("context", "stackDeployInline").
				Msg("Failed to persist stack deployment status after failed inline deploy")
		}

		if postDeploy != nil {
			postDeploy(deployCtx, deployErr)
		}

		return httperror.InternalServerError("Failed to deploy stack", deployErr)
	}

	stackutils.UpdateStackStatusFromDeploymentResult(stack, nil)

	if err := handler.DataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
		return tx.Stack().Update(stack.ID, stack)
	}); err != nil {
		return httperror.InternalServerError("Failed to persist stack deployment status", err)
	}

	if postDeploy != nil {
		postDeploy(deployCtx, nil)
	}

	return nil
}
