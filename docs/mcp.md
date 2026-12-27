# Manage requests with an AI (MCP)

Bichon Test has an MCP server. With it, an AI such as Claude Code can add, change and delete your saved
requests, and create automation tests, while you work in a **different project**. You don't need to open this project's folder.

The AI can only edit what is saved. It **cannot send requests or run tests** through this server.

- [1. Start Bichon Test](#1-start-bichon-test)
- [2. Connect your AI](#2-connect-your-ai): let the AI do it with a prompt, or do it yourself
- [3. Check the connection](#3-check-the-connection)
- [4. Add your first requests](#4-add-your-first-requests)
- [More prompts](#more-prompts)
- [See what the AI did](#see-what-the-ai-did)
- [What the AI can and cannot do](#what-the-ai-can-and-cannot-do)
- [Problems and solutions](#problems-and-solutions)

## 1. Start Bichon Test

In the folder of Bichon Test:

```sh
docker compose up -d
```

Open <http://localhost:5173> to see that it runs. It has to be running whenever the AI uses it.

The address of the MCP server is `http://localhost:5173/api/mcp`. If you changed `WEB_PORT` in `.env`, use
that port instead of 5173 everywhere in this guide.

## 2. Connect your AI

You do this once. Choose A **or** B.

### A. Let the AI connect itself

Open Claude Code in your **other** project and paste this prompt:

```text
Connect this Claude Code to my local MCP server "bichon-test". It stores my API requests.

- Address: http://localhost:5173/api/mcp
- Transport: HTTP (streamable). It needs no login, token or header.

Do this:
1. Check that the app is running: curl -s http://localhost:5173/api/v1/health
   If there is no answer, stop and tell me to start Bichon Test.
2. If the `claude` command is available, run:
   claude mcp add --transport http --scope user bichon-test http://localhost:5173/api/mcp
   and then `claude mcp list` to check that bichon-test is connected.
3. If the `claude` command is not available, add this to the file .mcp.json in the root of this
   project. Keep every other server that is already in the file:
   { "mcpServers": { "bichon-test": { "type": "http", "url": "http://localhost:5173/api/mcp" } } }
4. Tell me which of the two you did, and that I have to start a new session to use it.

Do not change anything else. Do not call any other address of Bichon Test, and do not send any of
the API requests saved in it: they may point at production.
```

Then **start a new session**: a running session does not see a new server.

### B. Do it yourself

**Claude Code, for all your projects.** Run this in a terminal:

```sh
claude mcp add --transport http --scope user bichon-test http://localhost:5173/api/mcp
```

**Claude Code, for one project**, or if the `claude` command is not found. Create `.mcp.json` in the root of
the other project:

```json
{
  "mcpServers": {
    "bichon-test": { "type": "http", "url": "http://localhost:5173/api/mcp" }
  }
}
```

Start a new session afterwards. With `.mcp.json`, Claude Code asks whether you trust the server: approve it.

**Another AI tool.** Any tool that supports MCP over HTTP can connect. Add a server with the address above, the
type "HTTP" or "streamable HTTP", and no authentication. Only Claude Code has been tested.

## 3. Check the connection

In the new session, type `/mcp`: `bichon-test` should be listed as connected. Or ask:

```text
List my collections in Bichon Test.
```

The AI should answer with the collections you see in the app.

## 4. Add your first requests

1. **Ask for a preview.** Nothing is saved yet:

   ```text
   Find all API routes in this project and prepare them for Bichon Test, in a collection named
   "Orders API". Show me a preview first: what would be added, and what already exists.
   Use {{baseUrl}} for the host and variables for ids. Add an example body where a route needs one.
   Do not write passwords or tokens into the requests.
   ```

2. **Look at the list**, and ask for changes if something is wrong.
3. **Save them:**

   ```text
   Looks good. Save them.
   ```

4. **Go back to the Bichon Test window.** The new requests appear in the list on the left.
5. **Add missing variables.** If the AI says that a variable such as `baseUrl` does not exist, press the gear
   next to the environment at the top and add it there. The AI cannot do this for you.
6. **Send a request yourself** in the app to try it.

## More prompts

Change requests:

```text
In Bichon Test, change "Create order": add the header X-Request-Source with the value web, and add
the field "note" to the body. Keep everything else.
```

Keep them up to date after a code change:

```text
I changed the routes in this branch. Compare them with the collection "Orders API" in Bichon Test.
Update what changed, add what is new, and list requests whose route is gone. Do not delete anything yet.
```

Delete requests:

```text
Delete the requests "Old login" and "Test 2" from the collection "Orders API" in Bichon Test.
Show me their ids and URLs first and wait for my OK.
```

Add a second request for the same address:

```text
In Bichon Test, add a variant of "List orders" with status=cancelled. Keep the existing one.
```

Create an automation test:

```text
In Bichon Test, create the automation test "Order flow": log in, create an order, then show that order.
Use the saved requests, and add missing ones first. The login answers {"data": {"token": "..."}} and
creating an order answers {"id": 12}.
```

The AI does not see responses, so give it an example like above if you can. Paths it had to guess are marked
**Not checked yet** in the test: run the test once yourself, then check them. What each step checks (status,
values) is part of its request.

Tell the AI about it permanently, in the `CLAUDE.md` of your other project:

```text
API requests are kept in Bichon Test (MCP server "bichon-test"). When you add or change a route, offer
to update its request there. Show a preview before you save, and never send the saved requests.
```

## See what the AI did

Open **AI activity** at the top of Bichon Test. It lists everything an AI did through the MCP server, newest
first, and updates by itself every 5 seconds: you can keep it open while the AI works.

| Result | Meaning |
| --- | --- |
| Read | The AI looked at something |
| Added, Changed, Deleted | The AI changed your saved requests, collections or automation tests |
| No change | A preview, or everything existed already |
| Refused | The AI tried something that is not allowed or not possible; nothing was changed |
| Failed | The app had an internal error; its log has the details |
| Running, Interrupted | The call has not ended yet, or never did because the app was stopped |

- **Click an entry** to see the details: the values before and after a change, everything a deleted request
  contained, or the reason why a call was refused.
- **Show** at the top right limits the list to changes, reads, or what was refused or failed.
- **Passwords are hidden** as `[[hidden]]`, in the same way as for the AI (see the limit below). When a password
  itself was changed, the entry says that a hidden part changed.
- **Each workspace has its own list**, so choose the workspace at the top first. A call that did not name one of
  your workspaces was refused, and is listed in all of them.
- **Changes from before this page existed** are listed too, but without the values and the name of the AI tool.
- **The AI chat of the app is in the same list**, as `Bichon chat` with the name of the model. It uses the same tools.
- **Nothing else is recorded.** What an AI does another way, such as with `curl`, is not in the list.
- The list cannot be edited or cleared in the app, and an AI has no tool to see or change it.
- If the app cannot write an entry, it refuses the call: an AI cannot change anything through the server without
  a trace.

## What the AI can and cannot do

| Tool | What it does |
| --- | --- |
| `list_requests` | Lists collections and requests, with method and URL |
| `get_request` | Shows one request, without credentials |
| `list_environments` | Lists environments and variables, without secret values |
| `list_auth_profiles` | Lists auth profiles: only id, name and type |
| `create_collection` | Creates a collection, or returns the one that has this name |
| `create_requests` | Adds up to 100 requests, or previews them |
| `update_request` | Changes the given fields of a request and keeps the others |
| `delete_requests` | Deletes requests by id and exact name; this cannot be undone |
| `list_automation_tests` | Lists the automation tests |
| `get_automation_test` | Shows the steps of a test and the values passed between them |
| `create_automation_test` | Saves a new test from saved requests |
| `update_automation_test` | Changes the name or the steps of a test and keeps the place of the boxes |

- **It cannot** send requests, run tests, delete collections or automation tests, or change environments, auth
  profiles or scripts.
- **No duplicates.** A request with the same method and address as an existing one is not added again, in any
  collection. A variant with other parameters, body or auth is added only if you ask for one.
- **Automation tests are protected.** A request that is used in one cannot be deleted by the AI.
- **A new host is pointed out.** When the AI changes the host of a request, the entry in **AI activity** says so:
  a login of the request is sent to the new host as soon as you send the request.
- **Changes are saved at once.** If you have unsaved changes in the same request, saving yours replaces the
  AI's.

### Keep your data safe

- **Passwords are hidden, with a limit.** Credentials in requests are shown to the AI as `[[hidden]]`. They are
  recognized by the name of the field (`password`, `Authorization`, `api_key`, …) and by known patterns. A
  secret in a field with another name, such as `note`, can be visible. Use auth profiles or secret variables.
- **Do not approve `curl` to your APIs.** An AI that may run commands on your computer could call an API that
  way, with or without this server. It is told not to, but you decide which commands you approve.
- **Only for your own computer.** The server has no login. Do not make it reachable from a network.

## Problems and solutions

| Problem | Solution |
| --- | --- |
| The AI does not know Bichon Test | Start a new session. Type `/mcp` to see whether the server is listed |
| `bichon-test` is listed but not connected | Start the app (`docker compose up -d`), open <http://localhost:5173>, then reconnect in `/mcp` |
| `claude: command not found` | Use `.mcp.json` (step 2B) |
| The address answers "not found" | The app is older than this feature: run `docker compose up -d --build` |
| It works in one project only | It was added with `.mcp.json`. Use the command with `--scope user` for all projects |
| "already exists" | The request is already saved: ask the AI to update it, or ask for a variant |
| A request cannot be deleted | An automation test uses it: remove it from the test first |
| "workspaceId is required" | You have several workspaces: tell the AI which one to use |
| New requests do not appear | Click into the Bichon Test window, or reload the page |
| You are not sure what the AI did | Open **AI activity** at the top of the app |
| "could not write this call to its activity log" | The database has a problem: check `docker compose ps` and `docker compose logs api` |

To disconnect: `claude mcp remove --scope user bichon-test`, or delete the entry from `.mcp.json`.
