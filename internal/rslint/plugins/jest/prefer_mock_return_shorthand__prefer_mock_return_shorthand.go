package jest

import (
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferMockReturnShorthandRule = shared.NewRule_prefer_mock_return_shorthand(shared.Config_prefer_mock_return_shorthand{
	Name: "jest/prefer-mock-return-shorthand",
})
