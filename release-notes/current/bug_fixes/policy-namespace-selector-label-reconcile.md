Fixed a namespace label change not being reconciled when a policy selects its targets with
`targetSelectors.namespaces.from: Selector`, so the policy was not attached to or detached from targets in that
namespace until an unrelated change triggered a reconcile.
