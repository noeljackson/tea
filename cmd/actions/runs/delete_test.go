// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package runs

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"code.gitea.io/tea/modules/config"

	"github.com/stretchr/testify/assert"
)

func TestCancelRepoActionRun(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api/v1/repos/o/r/actions/runs/12/cancel", r.URL.Path)
		assert.Equal(t, "token secret-token", r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	login := &config.Login{
		URL:   server.URL,
		Token: "secret-token",
	}

	err := cancelRepoActionRun(login, "o", "r", 12)
	assert.NoError(t, err)
}

func TestRunStatusIsDone(t *testing.T) {
	assert.True(t, runStatusIsDone("success"))
	assert.True(t, runStatusIsDone("cancelled"))
	assert.False(t, runStatusIsDone("waiting"))
	assert.False(t, runStatusIsDone("running"))
}
