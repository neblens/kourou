/**
 * @name Credential in telemetry
 * @description A query string, a signed link or an Authorization header must never reach a log or trace attribute, since a signed link is a credential.
 * @kind path-problem
 * @problem.severity error
 * @security-severity 7.5
 * @precision high
 * @id kourou/go/credential-in-telemetry
 * @tags security
 *       external/cwe/cwe-532
 */

import go

module CredentialConfig implements DataFlow::ConfigSig {
  predicate isSource(DataFlow::Node n) {
    exists(Field f |
      f.hasQualifiedName("net/url", "URL", "RawQuery") or
      f.hasQualifiedName("net/http", "Request", "RequestURI")
    |
      n = f.getARead()
    )
    or
    exists(Method m |
      m.hasQualifiedName("net/url", "URL", ["String", "Query", "RequestURI"]) or
      m.hasQualifiedName("github.com/neblens/kourou/server/common/links", "Signer", "URL")
    |
      n = m.getACall().getResult()
    )
    or
    exists(DataFlow::MethodCallNode c |
      c.getTarget().(Method).hasQualifiedName("net/http", "Header", ["Get", "Values"]) and
      c.getArgument(0).getStringValue().toLowerCase() = "authorization" and
      n = c.getResult()
    )
  }

  predicate isSink(DataFlow::Node n) {
    exists(Function f, int i | n = f.getACall().getArgument(i) |
      f.hasQualifiedName("go.opentelemetry.io/otel/attribute", ["String", "StringSlice"]) and i = 1
      or
      f.hasQualifiedName("go.opentelemetry.io/otel/log", "String") and i = 1
      or
      f.hasQualifiedName("github.com/neblens/kourou/core/telemetry", ["Info", "Warn", "Error"]) and
      i = 2
    )
  }
}

module CredentialFlow = TaintTracking::Global<CredentialConfig>;

import CredentialFlow::PathGraph

from CredentialFlow::PathNode source, CredentialFlow::PathNode sink
where CredentialFlow::flowPath(source, sink)
select sink.getNode(), source, sink, "This telemetry records a $@.", source.getNode(),
  "credential-bearing value"
