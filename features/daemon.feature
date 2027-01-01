Feature: Nothing to maintain
  The daemon that owns the data starts by itself, and nothing that i5 confirmed
  is lost.

  Background:
    Given I am in the project "mem1"

  Scenario: The daemon is killed
    Given the issue "Add CSV export"
    And codex runs "i5 take 1"
    When the daemon is killed
    And codex runs "i5 list"
    Then it prints:
      """
      1<tab>doing<tab>codex<tab>Add CSV export
      """

  Scenario: Many agents arrive before the daemon
    When 8 sessions of codex run "i5 list" at the same time
    Then 8 of them succeed

  Scenario: The database is not one
    Given the database is damaged
    When codex runs "i5 list"
    Then it fails with "is damaged or is not a database"
    And it fails with "Put a backup in its place"
