# Meal scan

Photograph a plate, see what is on it with calories and macros, and add it to
the day. The numbers are always shown as an estimate.

There are two ways in, and one shape for the plate
(`internal/mealscan/estimate`):

| | Coach chat | Nutrition page |
|---|---|---|
| Who reads the photo | The coach, in its own turn | `POST /nutrition/scans` (`internal/mealscan`) |
| What the person sees | The approval card, with `ApprovalCall.meal` set | The estimate, with grams they can change |
| What adds it | Approving `log_meal_estimate` | `POST /nutrition/log/estimates` |
| Limit | The coach message quota | `meal_scan`: 10 an hour on free, 30 on pro |

## Decisions

- **One entry a plate.** It is a `food_logs` row with a label and macros and no
  meal or ingredient behind it, so undo and delete treat it like any other.
- **The server does the sums.** The model gives grams of each nutrient; calories
  are 4/4/9 and 7 for alcohol. Calories a client sends back are ignored.
- **The client makes up the entry id**, and sends the same one on a retry. An id
  already in the log is not added again.
- **The chat card is answered with a fixed sentence**, added or not, and no
  second model call. The person asked for the numbers, so they stay in the
  thread after "Not now" too.
- **A card somebody typed past is withdrawn.** The entry goes on the day the
  button is pressed, so an old card would log yesterday's lunch as today's. In
  Telegram, a reply that corrects the plate goes to the coach as a new message
  instead of being asked for a yes or a no.
- **Outside agents (MCP) get the tool without the card**, so its description asks
  them to call it only once the person has said to log the plate. The rule that
  every photo gets a card is in the coach's own prompt.
- **Every photo of food gets a card**, also when the person did not say they ate
  it, and also at low confidence. They decide.
- **Where a scanned photo goes** is the same as for progress checks
  (`internal/photoassist`, and `docs/progress-checks.md`): the person's own
  provider or Khepri's Anthropic client, never the free chain.
  `GET /progress/assist` names it. Nothing is stored by a scan.

## Accuracy

`internal/mealscan/accuracy_live_test.go` measures the scan against plates of
known weight. It costs one paid call a photo. It fails when the median calorie
error is over 25%, or when a photo with no food in it is offered as a meal.
`coach_live_test.go`, beside it, checks on up to ten of the same photos that the
coach offers a card for food and for nothing else.

    EVAL_PROVIDER=anthropic ANTHROPIC_EFFORT=low MEAL_SCAN_PHOTOS=/path/to/plates \
      go test -tags live -count=1 -v -run Live ./internal/mealscan/

The folder holds the photos and a `plates.json`:

    [{"file": "bowl.jpg", "calories": 640}, {"file": "dog.jpg", "calories": 0}]
