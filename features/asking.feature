Feature: Ask a person and go on
  An agent that depends on a decision does not stop or guess. It asks, and the
  answer is there when it comes back.

  Background:
    Given I am in the project "mem1"
    And the issues "Add CSV export" and "Document the format"
    And codex runs "i5 take 2"
    And codex runs "i5 ask 2" with:
      """
      All columns, or the same as the list?
      """

  Scenario: What waits for me comes first
    When I run "i5 list"
    Then it prints:
      """
      2<tab>waiting<tab>codex<tab>Document the format
      1<tab>todo<tab>-<tab>Add CSV export
      """

  Scenario: My answer gives the issue back to who asked
    When I run "i5 note 2" with:
      """
      The same as the list.
      """
    Then it prints "2 has your note"
    When codex runs "i5 show 2"
    Then it prints:
      """
      issue: mem1/2
      state: doing
      owner: codex
      filed: me, <time>

      Document the format

      codex asked, <time>:
      All columns, or the same as the list?

      me wrote, <time>:
      The same as the list.
      """

  Scenario: The note of another agent is not my answer
    When claude-code runs "i5 note 2" with:
      """
      The list hides two columns.
      """
    Then it prints "2 is waiting for an answer"

  Scenario: Only the owner asks
    When claude-code runs "i5 ask 2" with:
      """
      Is this urgent?
      """
    Then it fails with "2 is with codex, who asks the questions about it. Leave a note: i5 note 2"
