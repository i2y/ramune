package rules

import (
	"sync"

	importPlugin "github.com/i2y/ramune/internal/rslint/plugins/import"
	jestPlugin "github.com/i2y/ramune/internal/rslint/plugins/jest"
	jsxA11yPlugin "github.com/i2y/ramune/internal/rslint/plugins/jsx_a11y"
	nodePlugin "github.com/i2y/ramune/internal/rslint/plugins/node"
	promisePlugin "github.com/i2y/ramune/internal/rslint/plugins/promise"
	reactPlugin "github.com/i2y/ramune/internal/rslint/plugins/react"
	reactHooksPlugin "github.com/i2y/ramune/internal/rslint/plugins/react_hooks"
	rstestPlugin "github.com/i2y/ramune/internal/rslint/plugins/rstest"
	typescriptPlugin "github.com/i2y/ramune/internal/rslint/plugins/typescript"
	unicornPlugin "github.com/i2y/ramune/internal/rslint/plugins/unicorn"
	"github.com/i2y/ramune/internal/rslint/rule"
	accessor_pairs "github.com/i2y/ramune/internal/rslint/rules/core"
	array_callback_return "github.com/i2y/ramune/internal/rslint/rules/core"
	arrow_body_style "github.com/i2y/ramune/internal/rslint/rules/core"
	block_scoped_var "github.com/i2y/ramune/internal/rslint/rules/core"
	camelcase "github.com/i2y/ramune/internal/rslint/rules/core"
	capitalized_comments "github.com/i2y/ramune/internal/rslint/rules/core"
	class_methods_use_this "github.com/i2y/ramune/internal/rslint/rules/core"
	complexity "github.com/i2y/ramune/internal/rslint/rules/core"
	consistent_return "github.com/i2y/ramune/internal/rslint/rules/core"
	consistent_this "github.com/i2y/ramune/internal/rslint/rules/core"
	constructor_super "github.com/i2y/ramune/internal/rslint/rules/core"
	curly "github.com/i2y/ramune/internal/rslint/rules/core"
	default_case "github.com/i2y/ramune/internal/rslint/rules/core"
	default_case_last "github.com/i2y/ramune/internal/rslint/rules/core"
	default_param_last "github.com/i2y/ramune/internal/rslint/rules/core"
	dot_notation "github.com/i2y/ramune/internal/rslint/rules/core"
	eqeqeq "github.com/i2y/ramune/internal/rslint/rules/core"
	for_direction "github.com/i2y/ramune/internal/rslint/rules/core"
	func_name_matching "github.com/i2y/ramune/internal/rslint/rules/core"
	func_names "github.com/i2y/ramune/internal/rslint/rules/core"
	func_style "github.com/i2y/ramune/internal/rslint/rules/core"
	getter_return "github.com/i2y/ramune/internal/rslint/rules/core"
	grouped_accessor_pairs "github.com/i2y/ramune/internal/rslint/rules/core"
	guard_for_in "github.com/i2y/ramune/internal/rslint/rules/core"
	id_denylist "github.com/i2y/ramune/internal/rslint/rules/core"
	id_length "github.com/i2y/ramune/internal/rslint/rules/core"
	id_match "github.com/i2y/ramune/internal/rslint/rules/core"
	init_declarations "github.com/i2y/ramune/internal/rslint/rules/core"
	logical_assignment_operators "github.com/i2y/ramune/internal/rslint/rules/core"
	max_classes_per_file "github.com/i2y/ramune/internal/rslint/rules/core"
	max_depth "github.com/i2y/ramune/internal/rslint/rules/core"
	max_lines "github.com/i2y/ramune/internal/rslint/rules/core"
	max_lines_per_function "github.com/i2y/ramune/internal/rslint/rules/core"
	max_nested_callbacks "github.com/i2y/ramune/internal/rslint/rules/core"
	max_params "github.com/i2y/ramune/internal/rslint/rules/core"
	max_statements "github.com/i2y/ramune/internal/rslint/rules/core"
	new_cap "github.com/i2y/ramune/internal/rslint/rules/core"
	no_alert "github.com/i2y/ramune/internal/rslint/rules/core"
	no_array_constructor "github.com/i2y/ramune/internal/rslint/rules/core"
	no_async_promise_executor "github.com/i2y/ramune/internal/rslint/rules/core"
	no_await_in_loop "github.com/i2y/ramune/internal/rslint/rules/core"
	no_bitwise "github.com/i2y/ramune/internal/rslint/rules/core"
	no_caller "github.com/i2y/ramune/internal/rslint/rules/core"
	no_case_declarations "github.com/i2y/ramune/internal/rslint/rules/core"
	no_class_assign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_compare_neg_zero "github.com/i2y/ramune/internal/rslint/rules/core"
	no_cond_assign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_console "github.com/i2y/ramune/internal/rslint/rules/core"
	no_const_assign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_constant_binary_expression "github.com/i2y/ramune/internal/rslint/rules/core"
	no_constant_condition "github.com/i2y/ramune/internal/rslint/rules/core"
	no_constructor_return "github.com/i2y/ramune/internal/rslint/rules/core"
	no_continue "github.com/i2y/ramune/internal/rslint/rules/core"
	no_control_regex "github.com/i2y/ramune/internal/rslint/rules/core"
	no_debugger "github.com/i2y/ramune/internal/rslint/rules/core"
	no_delete_var "github.com/i2y/ramune/internal/rslint/rules/core"
	no_div_regex "github.com/i2y/ramune/internal/rslint/rules/core"
	no_dupe_args "github.com/i2y/ramune/internal/rslint/rules/core"
	no_dupe_class_members "github.com/i2y/ramune/internal/rslint/rules/core"
	no_dupe_else_if "github.com/i2y/ramune/internal/rslint/rules/core"
	no_dupe_keys "github.com/i2y/ramune/internal/rslint/rules/core"
	no_duplicate_case "github.com/i2y/ramune/internal/rslint/rules/core"
	no_duplicate_imports "github.com/i2y/ramune/internal/rslint/rules/core"
	no_else_return "github.com/i2y/ramune/internal/rslint/rules/core"
	no_empty "github.com/i2y/ramune/internal/rslint/rules/core"
	no_empty_character_class "github.com/i2y/ramune/internal/rslint/rules/core"
	no_empty_function "github.com/i2y/ramune/internal/rslint/rules/core"
	no_empty_pattern "github.com/i2y/ramune/internal/rslint/rules/core"
	no_empty_static_block "github.com/i2y/ramune/internal/rslint/rules/core"
	no_eq_null "github.com/i2y/ramune/internal/rslint/rules/core"
	no_eval "github.com/i2y/ramune/internal/rslint/rules/core"
	no_ex_assign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_extend_native "github.com/i2y/ramune/internal/rslint/rules/core"
	no_extra_bind "github.com/i2y/ramune/internal/rslint/rules/core"
	no_extra_boolean_cast "github.com/i2y/ramune/internal/rslint/rules/core"
	no_extra_label "github.com/i2y/ramune/internal/rslint/rules/core"
	no_fallthrough "github.com/i2y/ramune/internal/rslint/rules/core"
	no_func_assign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_global_assign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_implicit_coercion "github.com/i2y/ramune/internal/rslint/rules/core"
	no_implicit_globals "github.com/i2y/ramune/internal/rslint/rules/core"
	no_implied_eval "github.com/i2y/ramune/internal/rslint/rules/core"
	no_import_assign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_inline_comments "github.com/i2y/ramune/internal/rslint/rules/core"
	no_inner_declarations "github.com/i2y/ramune/internal/rslint/rules/core"
	no_invalid_regexp "github.com/i2y/ramune/internal/rslint/rules/core"
	no_invalid_this "github.com/i2y/ramune/internal/rslint/rules/core"
	no_irregular_whitespace "github.com/i2y/ramune/internal/rslint/rules/core"
	no_iterator "github.com/i2y/ramune/internal/rslint/rules/core"
	no_label_var "github.com/i2y/ramune/internal/rslint/rules/core"
	no_labels "github.com/i2y/ramune/internal/rslint/rules/core"
	no_lone_blocks "github.com/i2y/ramune/internal/rslint/rules/core"
	no_lonely_if "github.com/i2y/ramune/internal/rslint/rules/core"
	no_loop_func "github.com/i2y/ramune/internal/rslint/rules/core"
	no_loss_of_precision "github.com/i2y/ramune/internal/rslint/rules/core"
	no_magic_numbers "github.com/i2y/ramune/internal/rslint/rules/core"
	no_misleading_character_class "github.com/i2y/ramune/internal/rslint/rules/core"
	no_multi_assign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_multi_str "github.com/i2y/ramune/internal/rslint/rules/core"
	no_negated_condition "github.com/i2y/ramune/internal/rslint/rules/core"
	no_nested_ternary "github.com/i2y/ramune/internal/rslint/rules/core"
	no_new "github.com/i2y/ramune/internal/rslint/rules/core"
	no_new_func "github.com/i2y/ramune/internal/rslint/rules/core"
	no_new_native_nonconstructor "github.com/i2y/ramune/internal/rslint/rules/core"
	no_new_object "github.com/i2y/ramune/internal/rslint/rules/core"
	no_new_symbol "github.com/i2y/ramune/internal/rslint/rules/core"
	no_new_wrappers "github.com/i2y/ramune/internal/rslint/rules/core"
	no_nonoctal_decimal_escape "github.com/i2y/ramune/internal/rslint/rules/core"
	no_obj_calls "github.com/i2y/ramune/internal/rslint/rules/core"
	no_object_constructor "github.com/i2y/ramune/internal/rslint/rules/core"
	no_octal "github.com/i2y/ramune/internal/rslint/rules/core"
	no_octal_escape "github.com/i2y/ramune/internal/rslint/rules/core"
	no_param_reassign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_plusplus "github.com/i2y/ramune/internal/rslint/rules/core"
	no_promise_executor_return "github.com/i2y/ramune/internal/rslint/rules/core"
	no_proto "github.com/i2y/ramune/internal/rslint/rules/core"
	no_prototype_builtins "github.com/i2y/ramune/internal/rslint/rules/core"
	no_redeclare "github.com/i2y/ramune/internal/rslint/rules/core"
	no_regex_spaces "github.com/i2y/ramune/internal/rslint/rules/core"
	no_restricted_exports "github.com/i2y/ramune/internal/rslint/rules/core"
	no_restricted_globals "github.com/i2y/ramune/internal/rslint/rules/core"
	no_restricted_imports "github.com/i2y/ramune/internal/rslint/rules/core"
	no_restricted_properties "github.com/i2y/ramune/internal/rslint/rules/core"
	no_restricted_syntax "github.com/i2y/ramune/internal/rslint/rules/core"
	no_return_assign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_script_url "github.com/i2y/ramune/internal/rslint/rules/core"
	no_self_assign "github.com/i2y/ramune/internal/rslint/rules/core"
	no_self_compare "github.com/i2y/ramune/internal/rslint/rules/core"
	no_sequences "github.com/i2y/ramune/internal/rslint/rules/core"
	no_setter_return "github.com/i2y/ramune/internal/rslint/rules/core"
	no_shadow "github.com/i2y/ramune/internal/rslint/rules/core"
	no_shadow_restricted_names "github.com/i2y/ramune/internal/rslint/rules/core"
	no_sparse_arrays "github.com/i2y/ramune/internal/rslint/rules/core"
	no_template_curly_in_string "github.com/i2y/ramune/internal/rslint/rules/core"
	no_ternary "github.com/i2y/ramune/internal/rslint/rules/core"
	no_this_before_super "github.com/i2y/ramune/internal/rslint/rules/core"
	no_throw_literal "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unassigned_vars "github.com/i2y/ramune/internal/rslint/rules/core"
	no_undef "github.com/i2y/ramune/internal/rslint/rules/core"
	no_undef_init "github.com/i2y/ramune/internal/rslint/rules/core"
	no_undefined "github.com/i2y/ramune/internal/rslint/rules/core"
	no_underscore_dangle "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unexpected_multiline "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unmodified_loop_condition "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unneeded_ternary "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unreachable "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unreachable_loop "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unsafe_finally "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unsafe_negation "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unsafe_optional_chaining "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unused_expressions "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unused_labels "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unused_private_class_members "github.com/i2y/ramune/internal/rslint/rules/core"
	no_unused_vars "github.com/i2y/ramune/internal/rslint/rules/core"
	no_use_before_define "github.com/i2y/ramune/internal/rslint/rules/core"
	no_useless_assignment "github.com/i2y/ramune/internal/rslint/rules/core"
	no_useless_backreference "github.com/i2y/ramune/internal/rslint/rules/core"
	no_useless_call "github.com/i2y/ramune/internal/rslint/rules/core"
	no_useless_catch "github.com/i2y/ramune/internal/rslint/rules/core"
	no_useless_computed_key "github.com/i2y/ramune/internal/rslint/rules/core"
	no_useless_concat "github.com/i2y/ramune/internal/rslint/rules/core"
	no_useless_constructor "github.com/i2y/ramune/internal/rslint/rules/core"
	no_useless_escape "github.com/i2y/ramune/internal/rslint/rules/core"
	no_useless_rename "github.com/i2y/ramune/internal/rslint/rules/core"
	no_useless_return "github.com/i2y/ramune/internal/rslint/rules/core"
	no_var "github.com/i2y/ramune/internal/rslint/rules/core"
	no_void "github.com/i2y/ramune/internal/rslint/rules/core"
	no_warning_comments "github.com/i2y/ramune/internal/rslint/rules/core"
	no_with "github.com/i2y/ramune/internal/rslint/rules/core"
	object_shorthand "github.com/i2y/ramune/internal/rslint/rules/core"
	one_var "github.com/i2y/ramune/internal/rslint/rules/core"
	operator_assignment "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_arrow_callback "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_const "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_destructuring "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_exponentiation_operator "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_named_capture_group "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_numeric_literals "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_object_has_own "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_object_spread "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_promise_reject_errors "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_regex_literals "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_rest_params "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_spread "github.com/i2y/ramune/internal/rslint/rules/core"
	prefer_template "github.com/i2y/ramune/internal/rslint/rules/core"
	preserve_caught_error "github.com/i2y/ramune/internal/rslint/rules/core"
	radix "github.com/i2y/ramune/internal/rslint/rules/core"
	require_atomic_updates "github.com/i2y/ramune/internal/rslint/rules/core"
	require_await "github.com/i2y/ramune/internal/rslint/rules/core"
	require_unicode_regexp "github.com/i2y/ramune/internal/rslint/rules/core"
	require_yield "github.com/i2y/ramune/internal/rslint/rules/core"
	sort_imports "github.com/i2y/ramune/internal/rslint/rules/core"
	sort_keys "github.com/i2y/ramune/internal/rslint/rules/core"
	sort_vars "github.com/i2y/ramune/internal/rslint/rules/core"
	strict "github.com/i2y/ramune/internal/rslint/rules/core"
	symbol_description "github.com/i2y/ramune/internal/rslint/rules/core"
	unicode_bom "github.com/i2y/ramune/internal/rslint/rules/core"
	use_isnan "github.com/i2y/ramune/internal/rslint/rules/core"
	valid_typeof "github.com/i2y/ramune/internal/rslint/rules/core"
	vars_on_top "github.com/i2y/ramune/internal/rslint/rules/core"
	yoda "github.com/i2y/ramune/internal/rslint/rules/core"
)

var allRuleCatalog = sync.OnceValue(func() *rule.Catalog {
	return rule.NewCatalog(allRules()...)
})

func allRules() []rule.Rule {
	var implementedRules []rule.Rule
	implementedRules = append(implementedRules, typescriptPlugin.GetAllRules()...)
	implementedRules = append(implementedRules, importPlugin.GetAllRules()...)
	implementedRules = append(implementedRules, reactPlugin.GetAllRules()...)
	implementedRules = append(implementedRules, reactHooksPlugin.GetAllRules()...)
	implementedRules = append(implementedRules, jestPlugin.GetAllRules()...)
	implementedRules = append(implementedRules, rstestPlugin.GetAllRules()...)
	implementedRules = append(implementedRules, jsxA11yPlugin.GetAllRules()...)
	implementedRules = append(implementedRules, nodePlugin.GetAllRules()...)
	implementedRules = append(implementedRules, promisePlugin.GetAllRules()...)
	implementedRules = append(implementedRules, unicornPlugin.GetAllRules()...)
	implementedRules = append(implementedRules, coreRules()...)
	return implementedRules
}

// All returns the shared immutable catalog containing every rule implemented
// in Go. It is safe to share across concurrent lint runs.
func All() *rule.Catalog {
	return allRuleCatalog()
}

func coreRules() []rule.Rule {
	return []rule.Rule{
		accessor_pairs.AccessorPairsRule,
		array_callback_return.ArrayCallbackReturnRule,
		arrow_body_style.ArrowBodyStyleRule,
		block_scoped_var.BlockScopedVarRule,
		camelcase.CamelcaseRule,
		capitalized_comments.CapitalizedCommentsRule,
		class_methods_use_this.ClassMethodsUseThisRule,
		complexity.ComplexityRule,
		consistent_return.ConsistentReturnRule,
		consistent_this.ConsistentThisRule,
		constructor_super.ConstructorSuperRule,
		curly.CurlyRule,
		default_case.DefaultCaseRule,
		default_case_last.DefaultCaseLastRule,
		default_param_last.DefaultParamLastRule,
		dot_notation.DotNotationRule,
		for_direction.ForDirectionRule,
		func_name_matching.FuncNameMatchingRule,
		func_names.FuncNamesRule,
		func_style.FuncStyleRule,
		getter_return.GetterReturnRule,
		grouped_accessor_pairs.GroupedAccessorPairsRule,
		guard_for_in.GuardForInRule,
		id_denylist.IdDenylistRule,
		id_length.IdLengthRule,
		id_match.IdMatchRule,
		init_declarations.InitDeclarationsRule,
		logical_assignment_operators.LogicalAssignmentOperatorsRule,
		max_classes_per_file.MaxClassesPerFileRule,
		max_depth.MaxDepthRule,
		max_lines.MaxLinesRule,
		max_lines_per_function.MaxLinesPerFunctionRule,
		max_nested_callbacks.MaxNestedCallbacksRule,
		max_params.MaxParamsRule,
		max_statements.MaxStatementsRule,
		new_cap.NewCapRule,
		no_alert.NoAlertRule,
		no_array_constructor.NoArrayConstructorRule,
		no_async_promise_executor.NoAsyncPromiseExecutorRule,
		no_await_in_loop.NoAwaitInLoopRule,
		no_bitwise.NoBitwiseRule,
		no_caller.NoCallerRule,
		no_case_declarations.NoCaseDeclarationsRule,
		no_class_assign.NoClassAssignRule,
		no_compare_neg_zero.NoCompareNegZeroRule,
		no_cond_assign.NoCondAssignRule,
		no_console.NoConsoleRule,
		no_const_assign.NoConstAssignRule,
		no_constant_binary_expression.NoConstantBinaryExpressionRule,
		no_constant_condition.NoConstantConditionRule,
		no_constructor_return.NoConstructorReturnRule,
		no_continue.NoContinueRule,
		no_control_regex.NoControlRegexRule,
		no_debugger.NoDebuggerRule,
		no_delete_var.NoDeleteVarRule,
		no_div_regex.NoDivRegexRule,
		no_dupe_args.NoDupeArgsRule,
		no_dupe_class_members.NoDupeClassMembersRule,
		no_dupe_keys.NoDupeKeysRule,
		no_duplicate_case.NoDuplicateCaseRule,
		no_duplicate_imports.NoDuplicateImportsRule,
		no_else_return.NoElseReturnRule,
		no_empty.NoEmptyRule,
		no_empty_function.NoEmptyFunctionRule,
		no_empty_pattern.NoEmptyPatternRule,
		no_empty_static_block.NoEmptyStaticBlockRule,
		no_eq_null.NoEqNullRule,
		no_eval.NoEvalRule,
		no_ex_assign.NoExAssignRule,
		no_extend_native.NoExtendNativeRule,
		no_extra_bind.NoExtraBindRule,
		no_extra_label.NoExtraLabelRule,
		no_label_var.NoLabelVarRule,
		no_labels.NoLabelsRule,
		no_func_assign.NoFuncAssignRule,
		no_global_assign.NoGlobalAssignRule,
		no_implicit_coercion.NoImplicitCoercionRule,
		no_implicit_globals.NoImplicitGlobalsRule,
		no_implied_eval.NoImpliedEvalRule,
		no_import_assign.NoImportAssignRule,
		no_inline_comments.NoInlineCommentsRule,
		no_inner_declarations.NoInnerDeclarationsRule,
		no_irregular_whitespace.NoIrregularWhitespaceRule,
		no_lone_blocks.NoLoneBlocksRule,
		no_lonely_if.NoLonelyIfRule,
		no_loop_func.NoLoopFuncRule,
		no_loss_of_precision.NoLossOfPrecisionRule,
		no_magic_numbers.NoMagicNumbersRule,
		no_misleading_character_class.NoMisleadingCharacterClassRule,
		no_new.NoNewRule,
		no_new_func.NoNewFuncRule,
		no_new_native_nonconstructor.NoNewNativeNonconstructorRule,
		no_new_wrappers.NoNewWrappersRule,
		no_object_constructor.NoObjectConstructorRule,
		no_restricted_exports.NoRestrictedExportsRule,
		no_restricted_globals.NoRestrictedGlobalsRule,
		no_restricted_imports.NoRestrictedImportsRule,
		no_restricted_properties.NoRestrictedPropertiesRule,
		no_restricted_syntax.NoRestrictedSyntaxRule,
		no_multi_assign.NoMultiAssignRule,
		no_multi_str.NoMultiStrRule,
		no_negated_condition.NoNegatedConditionRule,
		no_nested_ternary.NoNestedTernaryRule,
		no_nonoctal_decimal_escape.NoNonoctalDecimalEscapeRule,
		no_octal.NoOctalRule,
		no_octal_escape.NoOctalEscapeRule,
		no_param_reassign.NoParamReassignRule,
		no_plusplus.NoPlusplusRule,
		no_promise_executor_return.NoPromiseExecutorReturnRule,
		no_proto.NoProtoRule,
		no_redeclare.NoRedeclareRule,
		radix.RadixRule,
		no_regex_spaces.NoRegexSpacesRule,
		no_return_assign.NoReturnAssignRule,
		no_script_url.NoScriptUrlRule,
		no_self_assign.NoSelfAssignRule,
		no_self_compare.NoSelfCompareRule,
		no_sequences.NoSequencesRule,
		no_shadow.NoShadowRule,
		no_shadow_restricted_names.NoShadowRestrictedNamesRule,
		strict.StrictRule,
		no_template_curly_in_string.NoTemplateCurlyInStringRule,
		no_ternary.NoTernaryRule,
		no_useless_computed_key.NoUselessComputedKeyRule,
		no_useless_concat.NoUselessConcatRule,
		no_sparse_arrays.NoSparseArraysRule,
		no_extra_boolean_cast.NoExtraBooleanCastRule,
		no_unneeded_ternary.NoUnneededTernaryRule,
		no_undef.NoUndefRule,
		no_undef_init.NoUndefInitRule,
		no_undefined.NoUndefinedRule,
		no_underscore_dangle.NoUnderscoreDangleRule,
		no_unassigned_vars.NoUnassignedVarsRule,
		prefer_const.PreferConstRule,
		prefer_destructuring.PreferDestructuringRule,
		prefer_exponentiation_operator.PreferExponentiationOperatorRule,
		prefer_named_capture_group.PreferNamedCaptureGroupRule,
		prefer_numeric_literals.PreferNumericLiteralsRule,
		prefer_object_has_own.PreferObjectHasOwnRule,
		prefer_object_spread.PreferObjectSpreadRule,
		prefer_promise_reject_errors.PreferPromiseRejectErrorsRule,
		preserve_caught_error.PreserveCaughtErrorRule,
		prefer_regex_literals.PreferRegexLiteralsRule,
		prefer_template.PreferTemplateRule,
		no_this_before_super.NoThisBeforeSuperRule,
		no_var.NoVarRule,
		vars_on_top.VarsOnTopRule,
		no_void.NoVoidRule,
		no_warning_comments.NoWarningCommentsRule,
		no_with.NoWithRule,
		prefer_rest_params.PreferRestParamsRule,
		prefer_spread.PreferSpreadRule,
		no_empty_character_class.NoEmptyCharacterClassRule,
		no_invalid_regexp.NoInvalidRegexpRule,
		no_invalid_this.NoInvalidThisRule,
		no_iterator.NoIteratorRule,
		no_setter_return.NoSetterReturnRule,
		no_unsafe_negation.NoUnsafeNegationRule,
		no_obj_calls.NoObjCallsRule,
		no_new_object.NoNewObjectRule,
		no_new_symbol.NoNewSymbolRule,
		use_isnan.UseIsNaNRule,
		eqeqeq.EqeqeqRule,
		no_fallthrough.NoFallthroughRule,
		valid_typeof.ValidTypeofRule,
		no_unsafe_optional_chaining.NoUnsafeOptionalChainingRule,
		no_unsafe_finally.NoUnsafeFinallyRule,
		no_unmodified_loop_condition.NoUnmodifiedLoopConditionRule,
		no_unreachable.NoUnreachableRule,
		no_unreachable_loop.NoUnreachableLoopRule,
		require_atomic_updates.RequireAtomicUpdatesRule,
		object_shorthand.ObjectShorthandRule,
		no_unused_expressions.NoUnusedExpressionsRule,
		no_unused_labels.NoUnusedLabelsRule,
		no_unused_private_class_members.NoUnusedPrivateClassMembersRule,
		no_unused_vars.NoUnusedVarsRule,
		no_use_before_define.NoUseBeforeDefineRule,
		one_var.OneVarRule,
		prefer_arrow_callback.PreferArrowCallbackRule,
		no_dupe_else_if.NoDupeElseIfRule,
		no_throw_literal.NoThrowLiteralRule,
		no_useless_assignment.NoUselessAssignmentRule,
		no_useless_backreference.NoUselessBackreferenceRule,
		no_useless_call.NoUselessCallRule,
		no_useless_catch.NoUselessCatchRule,
		no_useless_escape.NoUselessEscapeRule,
		no_useless_rename.NoUselessRenameRule,
		no_useless_return.NoUselessReturnRule,
		no_useless_constructor.NoUselessConstructorRule,
		no_prototype_builtins.NoPrototypeBuiltinsRule,
		require_await.RequireAwaitRule,
		require_unicode_regexp.RequireUnicodeRegexpRule,
		require_yield.RequireYieldRule,
		symbol_description.SymbolDescriptionRule,
		no_unexpected_multiline.NoUnexpectedMultilineRule,
		unicode_bom.UnicodeBomRule,
		operator_assignment.OperatorAssignmentRule,
		sort_imports.SortImportsRule,
		sort_keys.SortKeysRule,
		sort_vars.SortVarsRule,
		yoda.YodaRule,
	}
}
