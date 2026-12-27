// Package connectors registers the built-in workflow capabilities.
package connectors

import (
	"github.com/hugoschool/area/backend/workflow"
)

func Register(catalog *workflow.Catalog, runtime *Runtime) error {
	if err := registerWebhook(catalog, runtime); err != nil {
		return err
	}
	if err := registerTimer(catalog); err != nil {
		return err
	}
	if err := registerGoogle(catalog, runtime); err != nil {
		return err
	}
	if err := registerRSS(catalog); err != nil {
		return err
	}
	if err := registerGitHub(catalog, runtime); err != nil {
		return err
	}
	if err := registerDiscord(catalog, runtime); err != nil {
		return err
	}
	return registerCoreConditions(catalog)
}
