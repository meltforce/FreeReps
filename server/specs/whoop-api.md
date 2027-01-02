# WHOOP API

What FreeReps relies on, taken from the [WHOOP developer documentation](https://developer.whoop.com/api)
on 2026-12-30. Nothing here has been checked against a live account yet.

## OAuth2

- Authorization: `https://api.prod.whoop.com/oauth/oauth2/auth`, token and
  refresh: `https://api.prod.whoop.com/oauth/oauth2/token` (form POST with
  `client_id` and `client_secret` in the body).
- Scopes: `offline read:sleep`. Without `offline` there is no refresh token. A
  refresh sends `scope=offline`.
- `state` has to be eight characters long.
- A refresh returns a new token pair and invalidates the old one. Of two
  concurrent refreshes the second fails.
- `DELETE /v2/user/access` revokes the access; 204 without a body.
- Creating an app needs a WHOOP membership. An app serves up to 10 members
  without approval.

## Sleep

`GET https://api.prod.whoop.com/developer/v2/activity/sleep`

| Parameter | Meaning |
|---|---|
| `limit` | page size, at most 25 |
| `start` | RFC 3339, inclusive |
| `nextToken` | `next_token` of the previous page; empty on the last page |

Records come newest first. Invented example:

```json
{
  "records": [
    {
      "start": "2026-03-01T22:30:00.000Z",
      "end": "2026-03-02T06:30:00.000Z",
      "timezone_offset": "+01:00",
      "nap": false,
      "score_state": "SCORED",
      "score": {
        "stage_summary": {
          "total_in_bed_time_milli": 28800000,
          "total_awake_time_milli": 1800000,
          "total_no_data_time_milli": 0,
          "total_light_sleep_time_milli": 14400000,
          "total_slow_wave_sleep_time_milli": 5400000,
          "total_rem_sleep_time_milli": 7200000
        }
      }
    }
  ],
  "next_token": ""
}
```

- There are no stage segments, only totals.
- `score_state` is `SCORED`, `PENDING_SCORE` (fetch again later) or `UNSCORABLE`.
  `score` is present only when scored.

## Limits

100 requests per minute and 10,000 per day. A 429 carries `X-RateLimit-Reset`,
the seconds until the limit resets.
