-- Called after verifying the credential and the signed confirmation. The
-- account, its authority and its queued work change together. Permanent
-- name reservations use HMACs. Only unfinished jobs need the actual name.
local user = p..'u:'..name
local key, serial, fingerprint, receipt = ARGV[5], ARGV[6], ARGV[7], ARGV[8]
if call('HGET',user,'key') ~= key or (call('HGET',user,'serial') or '0') ~= serial then
    return '!Your account changed. Sign in again.'
end
local choice = call('HGET',user,'comment_choice_v1') or ''
if choice ~= ARGV[9] then return '!Comment rules changed. Review account deletion again.' end
-- Journal the scope at retirement, since a restored snapshot may contain
-- an older preference. Replay supplies the scope from the verified journal.
local scope = ARGV[10]
if scope == 'all' and ARGV[11] ~= '' then
    call('ZADD',p..'retired','NX',call('ZCARD',p..'retired')+1,ARGV[11])
end
local id = call('ZCARD',p..'retired')+1
if call('ZADD',p..'retired','NX',id,fingerprint) ~= 1 then return '!Already retired.' end
local job = p..'erase:'..name
call('ZADD',p..'erasing',id,name)
call('HSET',job,'last',call('GET',p..'seq') or 0,'receipt',receipt,'comments',scope)
if receipt ~= '' then call('SET',p..'receipt:'..receipt,'pending','EX',2592000) end

-- All proposals together have a hard cap of 100. No other member can
-- open a proposal between the withdrawal and removal of this account.
for _,community in ipairs(call('ZRANGE',pending,0,-1)) do
    local pos = call('LPOS',p..'founders:'..community,name)
    if pos then withdraw(community,name,pos) end
end
local chat = call('HGET',user,'telegram')
if chat and call('GET',p..'tg:owner:'..chat) == name then
    call('DEL',p..'tg:owner:'..chat,p..'tg:cool:'..chat)
end
local invite = call('GET',p..'tg:invite:'..name)
if invite then call('DEL',p..'tg:start:'..invite) end
revokeSessions(p,name)
revokePasskeys(p,name)
for _,root in ipairs(call('ZRANGE',p..'subscriptions:'..name,0,-1)) do
    call('ZREM',p..'watchers:'..root,name)
    call('DEL',p..'notices:'..name..':'..root)
end
for _,prefix in ipairs({'tg:invite:','tg:pair:','tg:recover:','backup:chat:',
        'by:','by-stories:','by-comments:','activity:','following:','subscriptions:','saved:',
        'mentions:','replies:','direct:','unread:','alerts:','transactions:',
        'cool:story:','cool:comment:','voting:','pass:','avatar-saves:','profile-saves:'}) do
    call('DEL',p..prefix..name)
end
for day=siteDay-3,siteDay do
    for _,prefix in ipairs({'story:','comment:','report-limit:','proposal-limit:'}) do
        call('DEL',p..prefix..name..':'..day)
    end
end
call('ZREM',p..'members',name)
call('ZREM',p..'miniere:1:elo',name)
-- A secret ballot cannot be adjusted by subtracting one member's vote.
if call('ZREM',p..'site-founders',name) == 1 then
    call('INCR',p..'founder-round')
    closeElection(p,'')
    call('DEL',p..'ballots:')
end
cancelInvitation(p,name)
call('DEL',user)
call('INCR',p..'revision')
return 'pending'
