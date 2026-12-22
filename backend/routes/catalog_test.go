package routes_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/connectors"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/routes"
	"github.com/hugoschool/area/backend/workflow"
)

func TestCatalogIncludesTimerCapabilities(t *testing.T) {
	gin.SetMode(gin.TestMode)
	catalog := workflow.NewCatalog()
	if err := connectors.Register(catalog); err != nil {
		t.Fatalf("register connectors: %v", err)
	}
	registry, err := providers.Load(func(string) string { return "" })
	if err != nil {
		t.Fatalf("load providers: %v", err)
	}

	router := gin.New()
	router.GET("/catalog", routes.CatalogHandler(registry, catalog))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/catalog", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("catalog: expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var response struct {
		Services []struct {
			ID         string `json:"id"`
			Configured bool   `json:"configured"`
			Actions    []struct {
				Name    string `json:"name"`
				Trigger string `json:"trigger"`
				Params  []struct {
					Key    string   `json:"key"`
					Format string   `json:"format"`
					Max    *float64 `json:"max"`
				} `json:"params"`
			} `json:"actions"`
			Reactions []struct {
				Name   string `json:"name"`
				Params []struct {
					Key string   `json:"key"`
					Max *float64 `json:"max"`
				} `json:"params"`
			} `json:"reactions"`
		} `json:"services"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("catalog: invalid response: %v", err)
	}

	foundService := false
	for _, service := range response.Services {
		if service.ID != "timer" {
			continue
		}
		foundService = true
		if !service.Configured {
			t.Fatal("timer service should be configured")
		}
		actions := map[string]bool{}
		for _, action := range service.Actions {
			actions[action.Name] = action.Trigger == workflow.TriggerTimer
			if action.Name == "cron" {
				if len(action.Params) != 1 || action.Params[0].Key != "cron_expression" || action.Params[0].Format != workflow.ParamFormatCron {
					t.Fatalf("unexpected cron params in catalog: %+v", action.Params)
				}
			}
		}
		if !actions["every"] || !actions["cron"] {
			t.Fatalf("expected every and cron timer actions, got %+v", service.Actions)
		}
		foundWait := false
		for _, reaction := range service.Reactions {
			if reaction.Name != "wait" {
				continue
			}
			foundWait = true
			if len(reaction.Params) != 1 || reaction.Params[0].Key != "seconds" || reaction.Params[0].Max == nil || *reaction.Params[0].Max != 120 {
				t.Fatalf("unexpected wait params in catalog: %+v", reaction.Params)
			}
		}
		if !foundWait {
			t.Fatal("expected wait timer reaction in catalog")
		}
	}
	if !foundService {
		t.Fatal("timer service not found in catalog")
	}
}
