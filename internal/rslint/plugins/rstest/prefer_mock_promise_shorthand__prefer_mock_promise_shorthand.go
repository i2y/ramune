package rstest

import (
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferMockPromiseShorthandRule = shared.NewRule_prefer_mock_promise_shorthand(shared.Config_prefer_mock_promise_shorthand{
	Name: "rstest/prefer-mock-promise-shorthand",
})
