package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateOptions(t *testing.T) {
	plan := options{outPath: "p.json", cacheDir: "c", batchSize: 200}
	apply := options{confirm: true, planPath: "p.json", batchSize: 200}
	require.NoError(t, validateOptions(plan))
	require.NoError(t, validateOptions(apply))

	bad := []options{
		{confirm: true, batchSize: 200},
		{planPath: "p.json", outPath: "o", cacheDir: "c", batchSize: 200},
		{confirm: true, planPath: "p.json", outPath: "o", batchSize: 200},
		{confirm: true, planPath: "p.json", kexpBaseURL: "http://127.0.0.1:1", batchSize: 200},
		{cacheDir: "c", batchSize: 200},
		{outPath: "o", batchSize: 200},
		{outPath: "o", cacheDir: "c", batchSize: 0},
		{outPath: "o", cacheDir: "c", batchSize: maxBatchSize + 1},
		{outPath: "o", cacheDir: "c", batchSize: 200, kexpBaseURL: "https://api.kexp.org"},
		{outPath: "o", cacheDir: "c", batchSize: 200, kexpBaseURL: "http://10.0.0.1:80"},
		{outPath: "o", cacheDir: "c", batchSize: 200, kexpBaseURL: "ftp://127.0.0.1"},
	}
	for _, o := range bad {
		assert.Error(t, validateOptions(o), "%+v", o)
	}
	for _, ok := range []string{"http://127.0.0.1:8080", "http://localhost:1", "http://[::1]:9"} {
		assert.NoError(t, requireLoopback(ok), ok)
	}
}
