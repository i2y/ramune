package rstest

import rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"

var PaddingAroundExpectGroupsRule = rstestUtils.MakePaddingRule("rstest/padding-around-expect-groups", rstestUtils.PaddingExpect)
