package main

import "testing"

func TestResolveStartupProjectPrefersLink(t *testing.T) {
	project := resolveStartupProject("saved-project", "env-project", "gcloud-project", "link-project")
	if project != "link-project" {
		t.Fatalf("expected link project precedence, got %q", project)
	}
}

func TestResolveStartupProjectFallbackOrder(t *testing.T) {
	tests := []struct {
		name          string
		stateProject  string
		envProject    string
		gcloudProject string
		linkProject   string
		expected      string
	}{
		{
			name:          "uses saved project when link missing",
			stateProject:  "saved-project",
			envProject:    "env-project",
			gcloudProject: "gcloud-project",
			expected:      "saved-project",
		},
		{
			name:          "uses env when saved missing",
			envProject:    "env-project",
			gcloudProject: "gcloud-project",
			expected:      "env-project",
		},
		{
			name:          "uses gcloud when others missing",
			gcloudProject: "gcloud-project",
			expected:      "gcloud-project",
		},
		{
			name:     "returns empty when none provided",
			expected: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			project := resolveStartupProject(tc.stateProject, tc.envProject, tc.gcloudProject, tc.linkProject)
			if project != tc.expected {
				t.Fatalf("expected %q, got %q", tc.expected, project)
			}
		})
	}
}
