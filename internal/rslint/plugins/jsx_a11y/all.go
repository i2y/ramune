package jsx_a11y_plugin

import (
	"github.com/i2y/ramune/internal/rslint/rule"
)

func GetAllRules() []rule.Rule {
	return []rule.Rule{
		AltTextRule,
		AnchorAmbiguousTextRule,
		AnchorHasContentRule,
		AnchorIsValidRule,
		AriaActivedescendantHasTabindexRule,
		AriaPropsRule,
		AriaProptypesRule,
		AriaRoleRule,
		AriaUnsupportedElementsRule,
		AutocompleteValidRule,
		ClickEventsHaveKeyEventsRule,
		ControlHasAssociatedLabelRule,
		HeadingHasContentRule,
		HtmlHasLangRule,
		IframeHasTitleRule,
		ImgRedundantAltRule,
		InteractiveSupportsFocusRule,
		LabelHasAssociatedControlRule,
		LangRule,
		MediaHasCaptionRule,
		MouseEventsHaveKeyEventsRule,
		NoAccessKeyRule,
		NoAriaHiddenOnFocusableRule,
		NoAutofocusRule,
		NoDistractingElementsRule,
		NoInteractiveElementToNoninteractiveRoleRule,
		NoNoninteractiveElementInteractionsRule,
		NoNoninteractiveElementToInteractiveRoleRule,
		NoNoninteractiveTabindexRule,
		NoRedundantRolesRule,
		NoStaticElementInteractionsRule,
		PreferTagOverRoleRule,
		RoleHasRequiredAriaPropsRule,
		RoleSupportsAriaPropsRule,
		ScopeRule,
		TabindexNoPositiveRule,
	}
}
