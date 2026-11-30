package local

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOneRecipeIsReadByTheOperator(t *testing.T) {
	want := RecipeDetailJSON{Name: "researcher", Backend: "claude-code", Tools: []string{}, Tags: []RecipeTagJSON{}, Agents: []string{"r-1"},
		Workdir: RecipeWorkdirJSON{Git: &RecipeGitJSON{URL: "https://example.org/r.git", Ref: "main"}, Files: []string{}}}
	var asked string
	_, ts := newServer(t, &fakeLayer{}, WithRecipe(func(name string) (RecipeDetailJSON, error) {
		asked = name
		if name == "broken" {
			return RecipeDetailJSON{}, errors.New("recipes do not load")
		}
		if name != want.Name {
			return RecipeDetailJSON{}, fmt.Errorf("recipe %q: %w", name, ErrNotFound)
		}
		return want, nil
	}))
	c := &Client{URL: ts.URL, Token: token}
	got, err := c.Recipe(context.Background(), "researcher")
	require.NoError(t, err)
	assert.Equal(t, want, got)

	_, err = c.Recipe(context.Background(), "a/b")
	require.Error(t, err)
	assert.Equal(t, "a/b", asked, "a name is passed as one path element")
	assert.Equal(t, http.StatusNotFound, do(t, ts, "GET", "/v1/recipes/nope", "", bearer()).StatusCode)
	assert.Equal(t, http.StatusInternalServerError, do(t, ts, "GET", "/v1/recipes/broken", "", bearer()).StatusCode, "recipes that do not load are the page's error")
	assert.Equal(t, http.StatusUnauthorized, send(t, "GET", ts.URL+"/v1/recipes/researcher", "", nil, nil))

	_, plain := newServer(t, &fakeLayer{})
	assert.Equal(t, http.StatusNotFound, do(t, plain, "GET", "/v1/recipes/researcher", "", bearer()).StatusCode)
}
