package user

import (
	"errors"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	dserrors "github.com/portainer/portainer/api/dataservices/errors"
	"github.com/portainer/portainer/pkg/namefold"
)

type ServiceTx struct {
	dataservices.BaseDataServiceTx[portainer.User, portainer.UserID]
}

// UserByUsername returns a user by username.
func (service ServiceTx) UserByUsername(username string) (*portainer.User, error) {
	var u portainer.User

	err := service.Tx.GetAll(
		BucketName,
		&portainer.User{},
		dataservices.FirstFn(&u, func(e portainer.User) bool {
			return namefold.Equal(e.Username, username)
		}),
	)

	if errors.Is(err, dataservices.ErrStop) {
		return &u, nil
	}

	if err == nil {
		return nil, dserrors.ErrObjectNotFound
	}

	return nil, err
}

func (service ServiceTx) UserIDByUsername(username string) (portainer.UserID, error) {
	user, err := service.UserByUsername(username)
	if err != nil {
		return 0, err
	}

	if user == nil {
		return 0, dserrors.ErrObjectNotFound
	}
	return user.ID, nil
}

// UsersByRole return an array containing all the users with the specified role.
func (service ServiceTx) UsersByRole(role portainer.UserRole) ([]portainer.User, error) {
	var users = make([]portainer.User, 0)

	return users, service.Tx.GetAll(
		BucketName,
		&portainer.User{},
		dataservices.FilterFn(&users, func(e portainer.User) bool {
			return e.Role == role
		}),
	)
}

// CreateUser creates a new user.
func (service ServiceTx) Create(user *portainer.User) error {
	return service.Tx.CreateObject(
		BucketName,
		func(id uint64) (int, any) {
			user.ID = portainer.UserID(id)
			user.Username = namefold.ToLower(user.Username)

			return int(user.ID), user
		},
	)
}
