-- Only founders of this exact scope may change its admins. In particular
-- the ability to moderate everywhere never supplies a local approval.
local p,op,now,user,sub,name,version,seed = unpack(ARGV)
now = tonumber(now)
local call = redis.call
local versions,admins,ballots = p..'mod-versions',p..'mods:'..sub,p..'ballots:'..sub
if sub ~= '' and not call('ZSCORE',p..'subs',sub) then return '!Unknown community.' end
if barred(p,user,sub,now) then return restriction end
local roster,team = teamSignature(p,sub)
if not includes(team,user) or not seed or seed == '' then return '!Only founders here can manage admins.' end
local current = call('HGET',versions,sub) or '0'
if not version or not string.match(version,'^%d+$') then return '!Invalid admin form.' end
local target = p..'u:'..name
if not call('HGET',target,'created') or includes(team,name) then
    return '!Choose a member who is not already a founder here.'
end
local active,count = adminBallots(p,sub,now,roster,true)
local entry = active[name]
local marker = approvalMarker(seed,entry and entry.round or version)
local opening = op == 'nominate' or op == 'remove'
if opening then
    if current ~= version then return '!The admin list changed. Reload before continuing.' end
    if entry then return '!A proposal for this member is already open.' end
    if count >= 16 then return '!Too many open admin proposals.' end
    local own = 0
    for _,other in pairs(active) do
        if other.by == approvalMarker(seed,other.round) then own = own+1 end
    end
    if own >= 3 then return '!You already have three open admin proposals here.' end
    local removal = op == 'remove'
    if not removal and call('ZCARD',admins) >= 64 then return '!The admin list is full.' end
    local grant = call('HGET',target,'mod:'..sub)
    if (not removal and (siteAdmin(target) or grant)) or (removal and grant ~= '1') then
        return '!Check the current admin list.'
    end
    entry = {round=version,removal=removal,roster=roster,expires=now+7*86400,by=marker,votes={[marker]=true}}
-- Accept concurrent approvals on this proposal, never a form from
-- before it opened, even if it named the same member.
elseif not entry or tonumber(version) <= tonumber(entry.round) or tonumber(version) > tonumber(current) then
    return '!This proposal has closed.'
elseif op == 'cancel' and entry.by == marker then
    entry = nil
elseif op == 'withdraw' and entry.votes[marker] then
    entry.votes[marker] = nil
elseif op == 'approve' and not entry.votes[marker] then
    entry.votes[marker] = true
else
    return '!You cannot take that action on this proposal.'
end

-- Nomination is the first approval. One founder can decide alone, two
-- must agree, and an even split never changes a role.
if entry and approvals(entry)*2 > #team then
    if entry.removal then
        call('HDEL',target,'mod:'..sub)
        call('ZREM',admins,name)
        logDecision(p,sub,now,name,'adminremoved',0)
    else
        if call('ZCARD',admins) >= 64 then return '!The admin list is full.' end
        call('HSET',target,'mod:'..sub,1)
        call('ZADD',admins,now,name)
        logDecision(p,sub,now,name,'adminadded',0)
    end
    entry = nil
    call('INCR',p..'revision')
end
if entry then
    call('HSET',ballots,name,cjson.encode(entry))
    call('EXPIRE',ballots,7*86400)
else
    call('HDEL',ballots,name)
end
if opening or not entry then call('HINCRBY',versions,sub,1) end
return 'ok'
