-- All permissions, both approvals and the resulting grant are checked on
-- the primary. No role, founder list or vote count comes from the form.
local p,op,now,user,sub,name,version = unpack(ARGV)
now = tonumber(now)
local call = redis.call
local actor, target = p..'u:'..user, p..'u:'..name
local versions, roster, ballots = p..'mod-versions', p..'mods:'..sub, p..'ballots:'..sub
local function founder(who)
    return sub ~= '' and call('LPOS',p..'founders:'..sub,who) ~= false
       and call('HEXISTS',p..'u:'..who,'created') == 1
end
local admin = siteAdmin(actor)
if sub ~= '' and not call('ZSCORE',p..'subs',sub) then return '!Unknown community.' end
local eligible = founder(user)
if not admin and not eligible and not moderates(actor,sub) then
    return '!You cannot manage moderators here.'
end
if not call('HGET',actor,'created') or not call('HGET',target,'created') or siteAdmin(target) then
    return '!Choose an existing member.'
end
if (call('HGET',versions,sub) or '0') ~= version then
    return '!The moderator list changed. Reload before continuing.'
end
local function changed()
    call('HINCRBY',versions,sub,1)
    return 'ok'
end
local function grant()
    if call('ZCARD',roster) >= 64 then return '!The moderator list is full.' end
    call('HSET',target,'mod:'..sub,1)
    call('ZADD',roster,now,name)
    call('HDEL',ballots,name)
    logDecision(p,sub,now,user,'appoint',call('HGET',target,'serial') or 0)
    call('INCR',p..'revision')
    return changed()
end
if op == 'remove' then
    if not admin or call('HEXISTS',target,'mod:'..sub) == 0 then return '!Only site founders can remove a moderator.' end
    call('HDEL',target,'mod:'..sub)
    call('ZREM',roster,name)
    logDecision(p,sub,now,user,'dismiss',call('HGET',target,'serial') or 0)
    call('INCR',p..'revision')
    return changed()
end
if call('HEXISTS',target,'mod:'..sub) == 1 then return '!Already a moderator here.' end
if name == user then return '!You cannot nominate or vote for yourself.' end
-- Home has no founding ballot. Only a site founder can appoint there.
if sub == '' then
    if not admin or op ~= 'nominate' then return '!Only site founders appoint Home moderators.' end
    return grant()
end

local count = cleanBallots(p,sub,now)
local current = call('HGET',ballots,name)
if op == 'nominate' then
    if current then return '!This member has already been nominated.' end
    if count >= 16 then return '!This community has too many open nominations.' end
    local lifetime = 7*86400
    call('HSET',ballots,name,user..':'..(eligible and user or '')..':'..(now+lifetime))
    call('EXPIRE',ballots,lifetime)
    return changed()
end
if not current then return '!This nomination is closed.' end
local by,voter,expiry = string.match(current,'^([^:]+):([^:]*):(%d+)$')
if not call('HGET',p..'u:'..by,'created') then return '!This nomination is closed.' end
if op == 'cancel' and (admin or by == user) then
    call('HDEL',ballots,name)
elseif op == 'withdraw' and voter == user then
    call('HSET',ballots,name,by..'::'..expiry)
elseif op == 'approve' and eligible and voter ~= user then
    -- A second distinct, still active founding member closes the ballot.
    if voter ~= '' and founder(voter) then return grant() end
    call('HSET',ballots,name,by..':'..user..':'..expiry)
else
    return '!You cannot take that action on this nomination.'
end
return changed()
