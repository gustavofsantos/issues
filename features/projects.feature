Feature: Each repository has its own issues
  The project is the git repository of the current directory. There is nothing
  to set up.

  Background:
    Given I am in the project "waythrough"
    And the issues "Resolve renames" and "Support Zig"
    And I am in the project "mem1"
    And the issue "Add CSV export"

  Scenario: Numbers start at 1 in each project
    When codex runs "i5 list"
    Then it prints:
      """
      1<tab>todo<tab>-<tab>Add CSV export
      """

  Scenario: A worktree is the same project
    Given I am in a worktree of "mem1"
    When codex runs "i5 take 1"
    Then it prints "1 is yours"

  Scenario: Outside of a repository there is everything
    Given I am outside of any project
    When codex runs "i5 list"
    Then it prints:
      """
      waythrough/1<tab>todo<tab>-<tab>Resolve renames
      waythrough/2<tab>todo<tab>-<tab>Support Zig
      mem1/1<tab>todo<tab>-<tab>Add CSV export
      """
    When codex runs "i5 take 1"
    Then it fails with "1 of which project?"
    When codex runs "i5 take mem1/1"
    Then it prints "mem1/1 is yours"

  Scenario: An issue belongs to a project
    Given I am outside of any project
    When codex runs "i5 add" with:
      """
      Buy milk
      """
    Then it fails with "this directory is not in a git repository"
