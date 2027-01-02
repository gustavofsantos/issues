Feature: See it all in one list
  I keep i5 open beside my agents. What they do appears in it, and a key or two
  is enough for my part.

  Background:
    Given I am in the project "mem1"
    And the issues "Add CSV export" and "Document the format"
    And codex runs "i5 take 1"

  Scenario: I answer where the question is
    Given I open i5
    When codex runs "i5 ask 1" with:
      """
      All columns, or the same as the list?
      """
    Then the screen shows:
      """
      Waiting for you 1
      Add CSV export codex 1
      To do 1
      Document the format 2
      """
    When I press "up enter"
    Then the screen shows "All columns, or the same as the list?"
    When I press "n"
    And I type "The same as the list."
    And I press "enter"
    Then the screen shows:
      """
      Doing 1
      Add CSV export codex 1
      │ codex, <time>
      │ All columns, or the same as the list?
      │
      │ me, <time>
      │ The same as the list.
      """

  Scenario: I free an issue that an agent abandoned
    Given I open i5
    When I press "m up enter"
    Then the screen shows "1 is back in To do"
    When claude-code runs "i5 take 1"
    Then it prints "1 is yours"

  Scenario: I see where an issue goes before I leave it there
    Given I open i5
    When I press "m"
    Then the screen shows:
      """
      Done
      Add CSV export from Doing 1
      """
    When I press "esc"
    Then the screen shows:
      """
      Doing 1
      Add CSV export codex 1
      """
    When I press "m enter"
    Then the screen shows "1 is done"

  Scenario: An agent changes the issue that I am carrying
    Given I open i5
    When I press "m"
    Then the screen shows "from Doing"
    When codex runs "i5 done 1"
    Then the screen shows "1 changed meanwhile, so it was put back"

  Scenario: I write an issue
    Given I open i5
    When I press "a"
    And I type "Sort by date"
    And I press "enter"
    Then the screen shows "3 was added"
    When codex runs "i5 list todo"
    Then it prints:
      """
      2<tab>todo<tab>-<tab>Document the format
      3<tab>todo<tab>-<tab>Sort by date
      """

  Scenario: I write in my editor
    Given my editor will write:
      """
      Add CSV and TSV export

      With the same columns.
      """
    And I open i5
    When I press "e"
    Then the screen shows "1 was edited"
    When codex runs "i5 show 1"
    Then the last line is "With the same columns."

  Scenario Outline: Everything can be undone
    Given my editor will write:
      """
      Something else
      """
    And I open i5
    When I press "<keys>"
    Then the screen shows "1 <result>"
    When I press "ctrl+z"
    Then the screen shows:
      """
      Issues: 2 open
      Doing 1
      Add CSV export codex 1
      """
    And the screen no longer shows "ctrl+z undo"
    When codex runs "i5 show 1"
    Then the last line is "Add CSV export"

    Examples:
      | keys      | result        |
      | d         | was deleted   |
      | e         | was edited    |
      | m enter   | is done       |
      | n y enter | has your note |

  Scenario: I undo several changes, from the last to the first
    Given I open i5
    When I press "n y enter"
    Then the screen shows "1 has your note"
    When I press "m enter"
    Then the screen shows "1 is done"
    When I press "ctrl+z"
    Then the screen shows "1 has your note"
    When I press "d"
    Then the screen shows "1 was deleted"
    When I press "ctrl+z"
    Then the screen shows "1 has your note"
    When I press "ctrl+z"
    Then the screen no longer shows "ctrl+z undo"
    When codex runs "i5 show 1"
    Then it prints:
      """
      issue: mem1/1
      state: doing
      owner: codex
      filed: me, <time>

      Add CSV export
      """

  Scenario: Undoing does not undo what an agent did
    Given I open i5
    When I press "m up enter"
    Then the screen shows "1 is back in To do"
    When claude-code runs "i5 take 1"
    Then the screen shows "claude-code"
    When I press "ctrl+z"
    Then the screen shows "mem1/1 changed again after that, so nothing was undone."

  Scenario: Outside of a repository there is everything
    Given I am in the project "waythrough"
    And the issue "Rename across modules"
    And I am outside of any project
    And I open i5
    When I press "down down a"
    And I type "Rename in comments"
    And I press "enter"
    Then the screen shows:
      """
      Project: all
      Issues: 4 open
      Doing 1
      Add CSV export codex mem1/1
      To do 3
      Document the format mem1/2
      Rename across modules waythrough/1
      Rename in comments waythrough/2
      """
