/**
 * @name Route without authentication
 * @description Every /v1 and /admin route must check a service account key, an operator certificate or a signed link before it serves.
 * @kind problem
 * @problem.severity error
 * @security-severity 8.1
 * @precision high
 * @id kourou/go/unauthenticated-route
 * @tags security
 *       external/cwe/cwe-306
 */

import go

/** Holds if `f` checks a credential: Kourou's route wrappers and the signed link check. */
predicate checksCredential(Function f) {
  f.getName() = ["authed", "requireCert", "requireUploadLink"]
  or
  f.(Method).hasQualifiedName("github.com/neblens/kourou/server/common/links", "Verifier", "Check")
}

/** Holds if calling `f` checks a credential, directly or through the functions it calls. */
predicate reachesCheck(Function f) {
  checksCredential(f)
  or
  exists(CallExpr c | c.getEnclosingFunction() = f.getFuncDecl() | reachesCheck(c.getTarget()))
}

from DataFlow::MethodCallNode route, string pattern
where
  route.getTarget().(Method).hasQualifiedName("net/http", "ServeMux", ["Handle", "HandleFunc"]) and
  pattern = route.getArgument(0).getStringValue() and
  pattern.regexpMatch("([A-Z]+ )?/(v1|admin)/.*") and
  // A CORS preflight carries no credential by design.
  not pattern.matches("OPTIONS %") and
  not exists(CallExpr c |
    c.getParent*() = route.getArgument(1).asExpr() and reachesCheck(c.getTarget())
  )
select route, "Route " + pattern + " serves without checking a credential."
