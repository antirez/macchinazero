-- One private, short-lived ballot. Only the maintenance worker calls the
-- script without an actor. It cannot settle an election before its deadline.
local p, op, now, user, key, name, serial, round, marker = unpack(ARGV)
local call = redis.call
now = tonumber(now)
local due = op == 'finish' and #ARGV == 3
local sub = ARGV[10] or ''
if not due and op ~= 'resign' and op ~= 'decline' and barred(p,user,sub,now) then return restriction end
if due then
    -- Claim and resolve one due scope atomically, even with multiple workers.
    sub = call('ZRANGEBYSCORE',p..'founder-due','-inf',now,'LIMIT',0,1)[1]
    if not sub then return 'idle' end
elseif sub ~= '' and not call('ZSCORE',p..'subs',sub) then
    return '!Unknown community.'
end
local ballot,sequence = electionKeys(p,sub)
local function get(field) return call('HGET',ballot,field) end
local function close(result)
    closeElection(p,sub)
    return result
end
local expires = tonumber(get('expires') or 0)
if due and expires == 0 then return close('expired') end
local roster = electorate(p,sub)
table.sort(roster)
local count = #roster
local opening = op == 'nominate' or op == 'remove'
local removal = get('removal') == '1'
if due then
    if now < expires then return 'idle' end
    name,serial = get('candidate'),get('serial')
else
    if call('HGET',p..'u:'..user,'key') ~= key then return '!Your access key changed. Sign in again.' end
    if op == 'accept' or op == 'decline' then
        if user ~= name or removal then return '!Only a nominee can respond.' end
    elseif not includes(roster,user) then
        return '!Only current founders here can do that.'
    end
    if (call('GET',sequence) or '0') ~= round then return '!Reload the founders page before continuing.' end
    if op == 'resign' then
        if user ~= name then return '!You can only resign your own role.' end
    elseif opening then
        if expires > 0 then return '!A founder vote is already open.' end
        if name == user then return '!Choose another member.' end
        removal = op == 'remove'
    elseif expires <= now or get('candidate') ~= name or get('serial') ~= serial then
        return '!This vote is closed.'
    elseif removal and user == name then
        return '!You cannot vote on your own removal.'
    end
end

local target = p..'u:'..name
if call('HGET',target,'serial') ~= serial or not call('HGET',target,'created') then
    if due then return close('closed') end
    return '!The member changed. Reload the founders page.'
end

-- A local role must never alter Home privileges, Telegram or sessions
-- in other communities. Home changes retain the stronger session reset.
local function changeRole(result)
    local elected = result == 'elected'
    if sub == '' then
        revokeSessions(p,name)
        if elected then
            call('HSET',target,'mod',1,'founder',1)
            call('ZADD',p..'site-founders',now,name)
        else
            call('HDEL',target,'mod','founder')
            call('ZREM',p..'site-founders',name)
            call('DEL',p..'backup:chat:'..name)
        end
    elseif elected then
        call('ZADD',p..'team:'..sub,now,name)
        call('HSET',target,'mod:'..sub,'founder')
    else
        call('ZREM',p..'team:'..sub,name)
        call('HDEL',target,'mod:'..sub)
    end
    if elected then
        if sub == '' then call('HDEL',target,'mod:') end
        call('ZREM',p..'mods:'..sub,name)
    end
    -- A new electorate must decide any pending admin changes afresh.
    call('DEL',p..'ballots:'..sub)
    call('HINCRBY',p..'mod-versions',sub,1)
    logDecision(p,sub,now,name,result,0)
    call('INCR',p..'revision')
    return close(result)
end

-- Resignation is independent of voting. A changed electorate invalidates
-- any pending tally and any outstanding forms, including other resignations.
if op == 'resign' then
    if count < 2 then return '!Appoint another founder before stepping down.' end
    call('INCR',sequence)
    return changeRole('resigned')
end
if removal then
    if count < 3 or not includes(roster,name) then
        return close('!Removal requires at least three current founders.')
    end
elseif count == 0 or count >= founderLimit then
    return close('!The founder list cannot be extended.')
elseif includes(roster,name) or (sub == '' and call('HGET',target,'founder') == '1') then
    return close('!Choose someone who is not already a founder here.')
end

if opening then
    local week = 7*86400
    if not removal then
        local invites = p..'founder-invites:'..name
        -- Local invitations cannot consume the Home slot. A ballot due
        -- for settlement still needs key-rotation protection until closed.
        if sub ~= '' and call('ZCARD',invites) >= 20 then
            local pending = 0
            for _,other in ipairs(call('ZRANGE',invites,0,20)) do
                local otherBallot = electionKeys(p,other)
                if call('HGET',otherBallot,'candidate') ~= name then
                    call('ZREM',invites,other)
                elseif other ~= '' then
                    pending = pending+1
                end
            end
            if pending >= 20 then return '!Too many pending invitations for this member.' end
        end
        call('ZADD',invites,now+week,sub)
        call('EXPIRE',invites,week+86400)
    end
    call('ZADD',p..'founder-due',now+week,sub)
    call('INCR',sequence)
    call('HSET',ballot,'candidate',name,'serial',serial,'by',user,'expires',now+week,
         'roster',table.concat(roster,','),'removal',removal and 1 or 0,'yes',0,'no',0)
    -- Only a sole founder's nomination is itself an approval. As soon as
    -- a second founder joins, nomination and voting are separate again.
    if count == 1 then call('HSET',ballot,marker,1,'yes',1) end
    -- Allow the worker to catch up after downtime. Never accept a late vote.
    call('EXPIRE',ballot,week+86400)
    return 'open'
end
if get('roster') ~= table.concat(roster,',') then
    return close('!The founders changed. Start a new vote.')
end
if not due then
    if op == 'decline' or (op == 'cancel' and get('by') == user) then
        return close('closed')
    elseif op == 'accept' then
        call('HSET',ballot,'accepted',1)
    elseif op == 'yes' or op == 'no' then
        -- The marker signals participation only. No individual choice,
        -- order or vote timestamp is stored alongside it.
        if count == 1 or get(marker) then return '!You already voted.' end
        call('HSET',ballot,marker,1)
        call('HINCRBY',ballot,op,1)
    else
        return '!Invalid founder action.'
    end
end

-- Waiting for every eligible response (or the deadline) avoids exposing
-- when the deciding vote arrived. Abstentions never shrink the denominator.
local eligible = removal and count-1 or count
local yes = tonumber(get('yes'))
local consent = removal or get('accepted')
if not due and (not consent or yes+tonumber(get('no')) < eligible) then return 'open' end
if not consent or 3*yes < 2*eligible then return close('closed') end
return changeRole(removal and 'removed' or 'elected')
