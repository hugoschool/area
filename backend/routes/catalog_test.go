package routes_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/hugoschool/area/backend/connectors"
	"github.com/hugoschool/area/backend/providers"
	"github.com/hugoschool/area/backend/routes"
	"github.com/hugoschool/area/backend/workflow"
)

type catalogKey struct {
	Key string `json:"key"`
}

type catalogAction struct {
	Name            string       `json:"name"`
	RequiresAccount bool         `json:"requires_account"`
	Params          []catalogKey `json:"params"`
	Publishes       []catalogKey `json:"publishes"`
}

type catalogReaction struct {
	Name            string       `json:"name"`
	RequiresAccount bool         `json:"requires_account"`
	Params          []catalogKey `json:"params"`
	Publishes       []catalogKey `json:"publishes"`
}

type catalogService struct {
	ID        string            `json:"id"`
	Actions   []catalogAction   `json:"actions"`
	Reactions []catalogReaction `json:"reactions"`
}

func TestCatalogIncludesTimerCapabilities(t *testing.T) {
	gin.SetMode(gin.TestMode)
	catalog := workflow.NewCatalog()
	if err := connectors.Register(catalog, connectors.NewRuntime(connectors.Dependencies{})); err != nil {
		t.Fatalf("register connectors: %v", err)
	}
	registry, err := providers.Load(nil)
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

func TestCatalogExposesGitHubCapabilities(t *testing.T) {
	gin.SetMode(gin.TestMode)

	registry, err := providers.Load(nil)
	if err != nil {
		t.Fatalf("load providers: %v", err)
	}
	catalog := workflow.NewCatalog()
	if err := connectors.Register(catalog, connectors.NewRuntime(connectors.Dependencies{})); err != nil {
		t.Fatalf("register connectors: %v", err)
	}

	router := gin.New()
	router.GET("/catalog", routes.CatalogHandler(registry, catalog))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/catalog", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var response struct {
		Services []catalogService `json:"services"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("invalid catalog response %q: %v", w.Body.String(), err)
	}

	var github *catalogService
	for index := range response.Services {
		if response.Services[index].ID == "github" {
			github = &response.Services[index]
			break
		}
	}
	if github == nil {
		t.Fatal("github service missing from catalog")
	}

	actionKeys := map[string][]string{}
	for _, action := range github.Actions {
		if !action.RequiresAccount {
			t.Errorf("action %s should require an account", action.Name)
		}
		if len(action.Params) == 0 || len(action.Publishes) == 0 {
			t.Errorf("action %s should expose params and publishes", action.Name)
		}
		keys := make([]string, 0, len(action.Params))
		for _, param := range action.Params {
			keys = append(keys, param.Key)
		}
		actionKeys[action.Name] = keys
	}
	for _, name := range []string{"new_issue", "new_pr", "push"} {
		if _, ok := actionKeys[name]; !ok {
			t.Errorf("action %s missing from catalog", name)
		}
	}

	reactionKeys := map[string][]string{}
	for _, reaction := range github.Reactions {
		if !reaction.RequiresAccount {
			t.Errorf("reaction %s should require an account", reaction.Name)
		}
		if len(reaction.Params) == 0 || len(reaction.Publishes) == 0 {
			t.Errorf("reaction %s should expose params and publishes", reaction.Name)
		}
		keys := make([]string, 0, len(reaction.Params))
		for _, param := range reaction.Params {
			keys = append(keys, param.Key)
		}
		reactionKeys[reaction.Name] = keys
	}
	for _, name := range []string{"create_issue", "add_comment"} {
		if _, ok := reactionKeys[name]; !ok {
			t.Errorf("reaction %s missing from catalog", name)
		}
	}
}

func TestCatalogExposesDiscordCapabilities(t *testing.T) {
	gin.SetMode(gin.TestMode)

	registry, err := providers.Load(map[string]providers.OAuth2Credentials{
		"discord": {ClientID: "discord-id", ClientSecret: "discord-secret"},
	})
	if err != nil {
		t.Fatalf("load providers: %v", err)
	}
	catalog := workflow.NewCatalog()
	if err := connectors.Register(catalog, connectors.NewRuntime(connectors.Dependencies{Providers: registry})); err != nil {
		t.Fatalf("register connectors: %v", err)
	}
	router := gin.New()
	router.GET("/catalog", routes.CatalogHandler(registry, catalog))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/catalog", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	type capability struct {
		Name            string       `json:"name"`
		Trigger         string       `json:"trigger"`
		RequiresAccount bool         `json:"requires_account"`
		Params          []catalogKey `json:"params"`
		Publishes       []catalogKey `json:"publishes"`
	}
	type serviceResponse struct {
		ID          string       `json:"id"`
		Name        string       `json:"name"`
		Description string       `json:"description"`
		Auth        string       `json:"auth"`
		Configured  bool         `json:"configured"`
		Actions     []capability `json:"actions"`
		Reactions   []capability `json:"reactions"`
	}
	var decoded struct {
		Services []serviceResponse `json:"services"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	var service *serviceResponse
	for index := range decoded.Services {
		if decoded.Services[index].ID == "discord" {
			service = &decoded.Services[index]
			break
		}
	}
	if service == nil {
		t.Fatal("discord service missing from catalog")
	}
	if service.Name != "Discord" || service.Auth != "oauth2" || !service.Configured {
		t.Errorf("unexpected discord service: %+v", service)
	}
	if !strings.Contains(strings.ToLower(service.Description), "reaction") {
		t.Errorf("unexpected discord description: %q", service.Description)
	}
	if len(service.Actions) != 2 {
		t.Fatalf("expected 2 discord actions, got %+v", service.Actions)
	}
	for _, action := range service.Actions {
		if action.Trigger != workflow.TriggerEvent || !action.RequiresAccount {
			t.Errorf("unexpected discord action: %+v", action)
		}
		if len(action.Params) == 0 || len(action.Publishes) == 0 {
			t.Errorf("discord action %s missing params/publishes", action.Name)
		}
	}
	if len(service.Reactions) != 2 {
		t.Fatalf("expected 2 discord reactions, got %+v", service.Reactions)
	}
	for _, reaction := range service.Reactions {
		if !reaction.RequiresAccount || len(reaction.Params) == 0 || len(reaction.Publishes) == 0 {
			t.Errorf("unexpected discord reaction: %+v", reaction)
		}
	}
}
