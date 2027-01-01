Feature: Work without stepping on each other
  Many agents share a list. Each issue has one owner at a time.

  Background:
    Given I am in the project "mem1"
    And the issues "Fix the export button" and "Add CSV export"

  Scenario: From taken to done
    When codex runs "i5 take 1"
    Then it prints "1 is yours"
    When codex runs "i5 done 1"
    Then it prints "1 is done"
    When codex runs "i5 list"
    Then it prints:
      """
      2<tab>todo<tab>-<tab>Add CSV export
      """
    When codex runs "i5 list done"
    Then it prints:
      """
      1<tab>done<tab>codex<tab>Fix the export button
      """

  Scenario: An issue that someone has cannot be taken
    Given codex runs "i5 take 1"
    When claude-code runs "i5 take 1"
    Then it fails with "1 is with codex, doing since <time>. If that is not you, take another: i5 list todo"

  Scenario: Two sessions of the same agent are two agents
    When 8 sessions of codex run "i5 take 1" at the same time
    Then 1 of them succeeds

  Scenario: Only the owner or a person finishes an issue
    Given codex runs "i5 take 1"
    When claude-code runs "i5 done 1"
    Then it fails with "1 is with codex, who finishes it. Leave a note: i5 note 1"
    When I run "i5 done 1"
    Then it prints "1 is done"

  Scenario: What was done can be taken up again
    Given codex runs "i5 done 1"
    When claude-code runs "i5 take 1"
    Then it prints "1 is yours"

  Scenario: A session starts with the state of the project
    Given codex runs "i5 take 1"
    When claude-code runs "i5 guide"
    Then the last line is "Doing: 1 (codex). To do: 1."
