Feature: File what is left to do
  Whoever finds something that will not be done now writes it down, from any
  program that prints text.

  Background:
    Given I am in the project "mem1"

  Scenario: The first line is the title
    When codex runs "i5 add" with:
      """
      Tests are slow on macOS

      Most of the time goes to the daemon.
      """
    Then it prints "1"
    When codex runs "i5 show 1"
    Then it prints:
      """
      issue: mem1/1
      state: todo
      filed: codex, <time>

      Tests are slow on macOS

      Most of the time goes to the daemon.
      """

  Scenario: The list is for other programs to read
    Given the issues "Add CSV export" and "Document the format"
    When codex runs "i5 list"
    Then it prints:
      """
      1<tab>todo<tab>-<tab>Add CSV export
      2<tab>todo<tab>-<tab>Document the format
      """

  Scenario: The output of a failed command becomes an issue
    When codex runs "i5 add" with:
      """
      make check fails
      <esc>[31mFAIL<esc>[0m store_test.go:12
      """
    And codex runs "i5 show 1"
    Then the last line is "FAIL store_test.go:12"

  Scenario Outline: A mistake explains what to do
    When codex runs "<command>" with:
      """
      <text>
      """
    Then it fails with "<error>"
    And codex runs "i5 list"
    And it prints ""

    Examples:
      | command        | text | error                             |
      | i5 add         |      | the text is missing               |
      | i5 add Fix it  |      | i5 add <<'EOF'                    |
      | i5 take        |      | i5 take 12                        |
      | i5 take seven  |      | See what is open: i5 list         |
      | i5 take 7      |      | there is no issue 7               |
      | i5 list urgent |      | i5 list \| grep word              |
      | i5 delete 1    |      | See them all: i5 guide            |
