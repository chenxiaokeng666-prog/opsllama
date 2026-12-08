package prometheus

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMetricNameSelector(t *testing.T) {
	t.Parallel()

	// Valid metric names produce the same selector as plain string building.
	require.Equal(t, `{__name__="http_requests_total"}`, metricNameSelector("http_requests_total"))
	require.Equal(t, `{__name__="node:cpu:rate5m"}`, metricNameSelector("node:cpu:rate5m"))

	// A name that slipped past validation cannot close the string and inject
	// extra matchers: quotes and backslashes are escaped.
	require.Equal(t, `{__name__="up\",job=\"x"}`, metricNameSelector(`up",job="x`))
	require.Equal(t, `{__name__="a\\b"}`, metricNameSelector(`a\b`))
}
