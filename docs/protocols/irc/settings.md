# IRC settings

> [!TIP]
> This page contains the details about IRC settings. More general information about IRC support in matterbridge can be found in [README.md](README.md).

## Charset

If you know your charset, you can specify it manually.  Set to "autodetect" to try to detect this automatically.
 
The selected charset will be converted to utf-8 when sent to other, non-irc bridges.

- Setting: **OPTIONAL**
- Default: "utf-8"
- Format: *string*
- Example:
  ```toml
  Charset="utf-8"
  ```

## ColorNicks

ColorNicks will show each nickname in a different color.
Only works in IRC right now.  Will be overridden by UseRelayMsg if both are set.

- Setting: **OPTIONAL**, **RELOADABLE**
- Format: *boolean*
- Example:
  ```toml
  ColorNicks=true
  ```

## DebugLevel

Debug log verbosity.

- Setting: **OPTIONAL**
- Default: *0*
- Format: *int*
- Example:
  ```toml
  DebugLevel=1
  ```

## ForwardChannelURL

Public IRC address used in merged-forward viewing links. Set it separately in
each `[irc.name]` section, for example `ForwardChannelURL="irc://irc.example.com"`.
It is independent of `Server` and `UseTLS`, so a reverse proxy can expose a
different hostname, port or TLS setting. Use `ircs://` for a public TLS endpoint;
an explicit port and a trailing slash are optional. Do not include a channel,
query or credentials in this setting.

With this set, the entry is `irc://irc.example.com/#mb-forward-…?key`. Every
temporary channel has its own random `+k` password, included after `?`. Client
support for opening this link format varies; the equivalent command is
`/join #mb-forward-… key` on the corresponding network.

- Setting: **OPTIONAL**
- Default: `""` (display `/join #mb-forward-… key`)
- Format: *string*
- Example:
  ```toml
  ForwardChannelURL="ircs://irc.example.com:6697"
  ```

## JoinDelay

Delay in milliseconds between channel joins.
Only useful when you have a LOT of channels to join.

- Setting: **OPTIONAL**, **RELOADABLE**
- Default: *0*
- Format: *int*
- Example:
  ```toml
  JoinDelay=1000
  ```

## MessageDelay

Flood control.
Delay in milliseconds between each message send to the IRC server.

- Setting: **OPTIONAL**, **RELOADABLE**
- Default: *1300*
- Format: *int*
- Example:
  ```toml
  MessageDelay=1300
  ```

## MessageLength

Maximum length of message sent to irc server, including bot nick, user and hostname, channel name, formatted remote nick, etc.
If it exceeds, `<message clipped>` will be added to the message and multiple lines will be sent.
Can be overridden if the IRC server sets the LINELEN token in an ISUPPORT message.

- Setting: **OPTIONAL**, **RELOADABLE**
- Default: *512*
- Format: *int*
- Example:
  ```toml
  MessageLength=512
  ```

## MessageQueue

Maximum amount of messages to hold in queue. If queue is full 
messages will be dropped. 
`<message clipped>` will be add to the message that fills the queue.

- Setting: **OPTIONAL**, **RELOADABLE**
- Default: *30*
- Format: *int*
- Example:
  ```toml
  MessageQueue=30
  ```

## MessageSplit
Split messages on `MessageLength` instead of relying on the irc library to do it.

When the server supports `draft/multiline`, PRIVMSG and NOTICE use multiline
regardless of this setting. `MessageLength` still limits each fragment; the
server's `max-bytes` and `max-lines` limit each batch. RELAYMSG and CTCP ACTION
keep the existing splitting behavior. See [multiline support](README.md#are-multiline-messages-supported-on-ergo).

- Setting: **OPTIONAL**, **RELOADABLE**
- Default: *true*
- Format: *boolean*
- Example:
  ```toml
  MessageSplit=true
  ```

## Nick *
Your nick on irc. 

- Setting: REQUIRED
- Format: *string*
- Example:
  ```toml
  Nick="matterbot"
  ```

## NickServNick
If you registered your bot with a service like Nickserv on freenode.
Also being used when `UseSASL=true`
Note: when `UseSASL=true`, this is the name of *your* account.
Note: if you want do to quakenet auth, set NickServNick="Q@CServe.quakenet.org"

- Setting: **OPTIONAL**
- Format: *string*
- Example:
  ```toml
  NickServNick="nickserv"
  ```

## NickServPassword
The password you use if you registered your bot with a service like Nickserv on freenode.
Also being used when `UseSASL=true`
Also see `NickServNick`

- Setting: **OPTIONAL**
- Format: *string*
- Example:
  ```toml
  NickServPassword="secret"
  ```

## NickServUsername
Only used for quakenet auth.
See https://github.com/42wim/matterbridge/issues/263 for more info

- Setting: **OPTIONAL**
- Format: *string*
- Example:
  ```toml
  NickServUsername="username"
  ```

## NoSendJoinPart
Do not send joins/parts to other bridges
Currently works for messages from the following bridges: irc, mattermost, slack

- Setting: **OPTIONAL**
- Format: *boolean*
- Example:
  ```toml
  NoSendJoinPart=true
  ```

## Password 

Password for irc server (if necessary)

- Setting: **OPTIONAL**
- Format: *string*
- Example:
  ```toml
  Password="s3cret"
  ```

## Pingdelay

PingDelay specifies how long to wait to send a ping to the irc server.
You can use s for second, m for minute

- Setting: **OPTIONAL**, **RELOADABLE**
Default: "1m"
- Example:
  ```toml
  PingDelay="1m"
  ```

## RejoinDelay
Delay in seconds to rejoin a channel when kicked

- Setting: **OPTIONAL**, **RELOADABLE**
Default: 0
- Format: *int*
- Example:
  ```toml
  RejoinDelay=2
  ```

## RunCommands

RunCommands allows you to send RAW irc commands after connection

- Setting: **OPTIONAL**, **RELOADABLE**
- Format: *List<string>*
- Example:
  ```toml
  RunCommands=["PRIVMSG user :hello","PRIVMSG chanserv :something"]
  ```

## Server

irc server to connect to. 

- Setting: REQUIRED
- Format: *string* (hostname:port)
- Example:
  ```toml
  Server="irc.freenode.net:6667"
  ```

## StripMarkdown

Strips Markdown from messages

- Setting: **OPTIONAL**
- Format: *boolean*
- Example:
  ```toml
  StripMarkdown=true
  ```

## UseSASL

Enable SASL (PLAIN) authentication. (freenode requires this from eg AWS hosts)
It uses `NickServNick` and `NickServPassword` as login and password

- Setting: **OPTIONAL**
- Format: *boolean*
- Example:
  ```toml
  UseSASL=true
  ```

## UseTLS

Enable to use TLS connection to your irc server. 

- Setting: **OPTIONAL**
- Format: *boolean*
- Example:
  ```toml
  UseTLS=true
  ```

## UseRelayMsg

Enable to replace bot's nick with user's nick.
Will override Colornicks if both are set.
- Include the server's reserved separator in `RemoteNickFormat` (`/` on Ergo by default).
The server has to support RELAYMSG.
Bot may need to be channel operator to use RELAYMSG.

- Setting: OPTIONAL
- Default: false
- Format: *boolean*
- Example:
  ```toml
  UseRelayMsg=true
  ```

Ergo enables `server.relaymsg.enabled` and `available-to-chanops` by default.
Give the bot channel operator status (`+o`), or an IRC operator role with the
`relaymsg` capability. Relayed nicknames are sanitized for the server's character
set; include `{USERID}` to distinguish users with identical names.

```toml
UseRelayMsg=true
RemoteNickFormat="{NICK}-{USERID}/{PROTOCOL}"
```

RELAYMSG supports native IRCv3 replies when `PreserveThreading` is enabled.
Long RELAYMSG messages are split at UTF-8 boundaries even with `MessageSplit=false`,
because the IRC library only splits PRIVMSG and NOTICE.
For relayed OneBot users, `@virtual-nick` and a leading `virtual-nick:` resolve
to QQ mentions. See [OneBot virtual nicknames](../onebot/README.md#ergo-relaymsg-虚拟昵称)
for mention syntax and cache scope.

## MediaLinkToken / MediaLinkHostRegex

Opt in to downloading `[token](URL)` or `[token:filename](URL)` links anywhere
in a message as standard attachments for other gateway destinations. A message
can contain multiple links and text; `![token](URL)` is also accepted. `MediaLinkToken`
is empty by default; enabling it requires a nonempty Go regular expression string in
`MediaLinkHostRegex`. It is compiled at startup and matched against the entire
hostname, case-insensitively; the scheme, port and path are not part of the match.
Use `|` to allow multiple hosts and escape literal dots with `\.`. Empty or invalid
patterns prevent startup when the token is enabled. Only HTTPS URLs are downloaded.
Redirects and private addresses are rejected. `MediaLinkTimeout` defaults to 30
seconds for the entire message's attachment downloads, including queued links;
`MediaDownloadSize` and
`MediaDownloadBlacklist` also apply. An optional `MediaLinkAccounts` list checks
the sender's server-issued `account-tag`, rather than their nick.

```toml
MediaLinkToken = "replace-media-token"
MediaLinkHostRegex = 'litter\.catbox\.moe|cdn[0-9]+\.example\.com'
```

Set `MediaLinkUserAgent` under the IRC account to override the `User-Agent`
header for these HTTP downloads. An unset or empty value keeps Go's default
`Go-http-client/1.1`. Some hosts reject that default but accept a browser's
User-Agent; use the full value accepted by the host.

When enabled, HTTP(S) Markdown links have their label stripped before validation.
Successful links become attachments in source order; text is retained and failed
links remain as URLs, without the token. Bare URLs are unchanged. Up to four files
are downloaded concurrently per IRC account; more links in a message are queued. See
[IRC upload links](../onebot/README.md#irc-上传链接转附件) for configuration and message examples.

## MediaUploadPath

Opt in to reading local files as attachments with `[](media://xxxx/1.png)`.
Everything after `media://` is relative to the configured directory: the example
reads `<MediaUploadPath>/xxxx/1.png`. The directory must already exist and be
readable by matterbridge; mount it into the matterbridge container when needed.
This setting is empty (disabled) by default and is independent of
`MediaDownloadPath`, which stores received attachments.

```toml
MediaUploadPath = "/srv/matterbridge/upload"
MediaLinkAccounts = ["alice"] # Optional Ergo login account allowlist.
MediaDownloadSize = 10485760
```

No HTTP token or host regex is required. `[:filename](media://path)` requests an
explicit attachment filename; `[token](media://path)` and `[token:filename](media://path)`
also work when the token matches `MediaLinkToken`. Escape spaces, `?` and `#` in
paths with percent encoding. Only regular files inside the directory are read;
absolute paths, `..` components and symlinks escaping the directory are rejected.
The account allowlist, configured-channel check, file size limit, filename blacklist
and shared download concurrency limit also apply to local files.

Local and HTTPS attachments can be mixed in one message. Successful references
become attachments in source order, preserving surrounding text; failed reads
retain the `media://` reference. Bare references, actions and NOTICE messages
do not read files. A local reference cannot serve as a public download link;
qqofficial reports an upload failure with the reference if uploading fails.

## UseRelayFallback

Enable to replace empty post-sanitizing relayed nick with a fallback.
This can potentially allow for anonymized messages to be sent to IRC bridges.
If this is set to false, and a sanitized nick results as empty,
then the message will be dropped instead of relayed.

- Setting: OPTIONAL
- Default: true
- Format: *boolean*
- Example:
  ```toml
  UseRelayMsg=true
  ```

## RelayFallbackNick

The nick to replace empty sanitized nicks when using UseRelayMsg

- Setting: OPTIONAL
- Default: "unknown"
- Format: *string*
- Example:
  ```toml
  RelayFallbackNick="unknown"
  ```

## VerboseJoinPart

Enable to show verbose users joins/parts (ident@host) from other bridges
Currently works for messages from the following bridges: irc

- Setting: **OPTIONAL **
- Format: *boolean*
- Example:
  ```toml
  VerboseJoinPart=true
  ```

## DoubleColonPrefix

> [!WARNING]
> We are unsure what this setting is doing. If noone provides
> actual documentation on the usecase, it will be removed
> in a future release.

Adds a leading colon (`:`) when a message starts with another colon
and contains no whitespace. For example, turns `:D` into `::D`, potentially
breaking emote/emoji shortcodes.

- Setting: **OPTIONAL**
- Format: *boolean*
- Example:
  ```toml
  DoubleColonPrefix=true
  ```
