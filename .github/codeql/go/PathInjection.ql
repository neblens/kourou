/**
 * @name Uncontrolled data used in a path or storage key
 * @description A client value reaching a file path or a storage key without a canonical ID check can reach another organization's files.
 * @kind path-problem
 * @problem.severity error
 * @security-severity 7.5
 * @precision high
 * @id kourou/go/path-injection
 * @tags security
 *       external/cwe/cwe-022
 */

// The stock go/path-injection, run here so this pack's models apply to it.
import go
import semmle.go.security.TaintedPath
import TaintedPath::Flow::PathGraph

from TaintedPath::Flow::PathNode source, TaintedPath::Flow::PathNode sink
where TaintedPath::Flow::flowPath(source, sink)
select sink.getNode(), source, sink, "This path or storage key depends on a $@.", source.getNode(),
  "user-provided value"
