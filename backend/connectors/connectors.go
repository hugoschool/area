// Package connectors registers the built-in workflow capabilities.
package connectors

import (
	"github.com/hugoschool/area/backend/workflow"
)

func Register(catalog *workflow.Catalog) error {
	if err := registerWebhook(catalog); err != nil {
		return err
	}
	if err := registerTimer(catalog); err != nil {
		return err
	}
	if err := registerGoogle(catalog); err != nil {
		return err
	}
	if err := registerRSS(catalog); err != nil {
		return err
	}
	if err := registerGitHub(catalog); err != nil {
		return err
	}
	return registerCoreConditions(catalog)
}
