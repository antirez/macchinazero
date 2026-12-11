-- Pending founders have 8 streetcred set aside, never subject to a TTL.
-- The first list member is the creator. Only later entries count as votes.
local p, op, now, name, sub = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4], ARGV[5]
local call = redis.call
local pending, quorum, versions = p..'proposals', p..'quorum', p..'proposal-versions'
local cutoff = now - 48*3600
local price = 8

local function newVersion(community)
    call('HSET',versions,community,call('INCR',p..'proposal-seq'))
end

-- Original proposals were debited at creation. Account for those debits
-- exactly once, without restarting their clocks or taking a second payment.
if op == 'adopt' then
    for _,community in ipairs(call('ZRANGE',pending,0,-1)) do
        if not call('HGET',versions,community) then
            local key = p..'founders:'..community
            local members = call('LRANGE',key,0,-1)
            if #members == 0 then return '!Missing legacy founders.' end
            for _,member in ipairs(members) do
                if not call('HGET',p..'u:'..member,'created') then return '!Missing founder account.' end
            end
            call('PERSIST',key)
            for _,member in ipairs(members) do
                call('HINCRBY',p..'u:'..member,'held',price)
            end
            newVersion(community)
        end
    end
    return 'ok'
end

local function release(member, community, reason)
    local key = p..'u:'..member
    call('HINCRBY',key,'held',-price)
    -- Opening consumes the hold. Do not charge the spendable balance twice.
    change(p,now,member,reason == 'opened' and 0 or price,reason,community)
end

-- A proposal has at most 101 participants. Removing it from the deadline
-- index and settling all its holds is one indivisible operation.
local function finish(community, reason)
    local key = p..'founders:'..community
    for _,member in ipairs(call('LRANGE',key,0,-1)) do release(member,community,reason) end
    call('ZREM',pending,community)
    call('HDEL',quorum,community)
    call('HDEL',versions,community)
    if reason ~= 'opened' then
        call('DEL',key)
    else
        call('ZADD',p..'subs',now,community)
    end
end

if op == 'expire' then
    -- Limit catch-up work after downtime. All workers may run the sweep.
    for _,community in ipairs(call('ZRANGEBYSCORE',pending,'-inf',cutoff,'LIMIT',0,8)) do
        finish(community,'expired')
    end
    return 'ok'
end

local account = p..'u:'..name
if not call('HGET',account,'created') then return '!Sign in first.' end
local open = call('ZSCORE',p..'subs',sub)
if op == 'subscribe' or op == 'unsubscribe' then
    if not open then return '!Unknown community.' end
    local key = p..'following:'..name
    if op == 'unsubscribe' then
        call('SREM',key,sub)
    elseif call('SISMEMBER',key,sub) == 0 then
        if call('SCARD',key) >= 32 then return '!You can follow up to 32 communities.' end
        call('SADD',key,sub)
    end
    return 'ok'
end

if open then return '!This community is already open.' end
local founders = p..'founders:'..sub
local started = tonumber(call('ZSCORE',pending,sub))
-- A late vote must never beat the sweep, even if the worker is offline.
if started and started <= cutoff then
    finish(sub,'expired')
    started = nil
end
local required, daily
if op == 'propose' then
    if started then return '!This community has already been proposed.' end
    if call('ZCARD',pending) >= 100 then return '!The proposals list is full.' end
    -- The list has at most 100 entries. Read the actual creators so old
    -- proposals count too, with no second index to reconcile after refunds.
    local active = 0
    for _,other in ipairs(call('ZRANGEBYSCORE',pending,'('..cutoff,'+inf')) do
        if call('LRANGE',p..'founders:'..other,0,0)[1] == name then active = active+1 end
    end
    if active >= 3 then return '!You already have three open proposals.' end
    daily = p..'proposal-limit:'..name..':'..math.floor(now/86400)
    if tonumber(call('GET',daily) or 0) >= 5 then return '!Daily proposal limit reached.' end
    required = tonumber(ARGV[6])
elseif op == 'back' or op == 'withdraw' then
    if not started then return '!This proposal has closed.' end
    -- Web forms carry the version they displayed. A cancelled proposal
    -- may be replaced under the same name, even in the same second.
    if ARGV[7] and ARGV[7] ~= call('HGET',versions,sub) then
        return '!This proposal changed. Reload before continuing.'
    end
    local pos = call('LPOS',founders,name)
    if op == 'withdraw' then
        if not pos then return '!You have no streetcred held here.' end
        if pos == 0 then
            finish(sub,'cancelled')
            return 'cancelled'
        end
        -- Preserve the order of the remaining founders, including the creator.
        local members = call('LRANGE',founders,0,-1)
        table.remove(members,pos+1)
        call('DEL',founders)
        call('RPUSH',founders,unpack(members))
        release(name,sub,'withdrawn')
        newVersion(sub)
        return 'withdrawn'
    end
    if pos then return '!You are already a founder.' end
    required = tonumber(call('HGET',quorum,sub))
else
    return '!Unknown action.'
end
if tonumber(call('HGET',account,'balance')) < price then return '!Founding costs 8 streetcred.' end
if op == 'propose' and ARGV[7] and not call('SET',p..'proposed:'..ARGV[7],1,'NX','EX',3601) then
    return '!This proposal form was already used. Reload before continuing.'
end
change(p,now,name,-price,op,sub)
call('HINCRBY',account,'held',price)
local count = call('RPUSH',founders,name)
if op == 'propose' then
    call('INCR',daily)
    call('EXPIRE',daily,86400)
    call('HSET',quorum,sub,required)
    call('ZADD',pending,now,sub)
    newVersion(sub)
elseif count-1 >= required then
    finish(sub,'opened')
    return 'open'
end
return 'pending'
