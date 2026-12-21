-- Original proposals were debited at creation. Account for those debits
-- exactly once, without restarting their clocks or taking a second payment.
if op == 'adopt' then
    -- Rebuild vote order at startup from the at most 100 pending proposals.
    local entries = call('ZRANGE',pending,0,99,'WITHSCORES')
    call('DEL',p..'proposal-votes')
    for i=1,#entries,2 do
        local community, started = entries[i], tonumber(entries[i+1])
        local key = p..'founders:'..community
        if tonumber(call('HGET',quorum,community) or 0) >= founderLimit then
            return '!Review oversized proposal for /'..community..'.'
        end
        if not call('HGET',versions,community) then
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
        rankProposal(community,started,call('LLEN',key))
    end
    return 'ok'
end

if op == 'expire' then
    -- Limit catch-up work after downtime. All workers may run the sweep.
    for _,community in ipairs(call('ZRANGEBYSCORE',pending,'-inf',cutoff,'LIMIT',0,8)) do
        finish(community,'expired')
    end
    -- Unlisting only affects discovery. The next story relists the community.
    local stale = call('ZRANGEBYSCORE',p..'directory','-inf',now-directoryLifetime,'LIMIT',0,64)
    if #stale > 0 then
        call('ZREM',p..'directory',unpack(stale))
        call('ZREM',p..'directory:posts',unpack(stale))
    end
    return 'ok'
end

if (op == 'propose' or op == 'back') and barred(p,name,'',now) then return restriction end
local account = p..'u:'..name
if not call('HGET',account,'created') then return '!Sign in first.' end
local open = call('ZSCORE',p..'subs',sub)
if op == 'subscribe' or op == 'unsubscribe' then
    if not open then return '!Unknown community.' end
    if op == 'unsubscribe' then
        call('SREM',p..'following:'..name,sub)
    elseif not subscribe(name,sub) then
        return '!You can follow up to 32 communities.'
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
    daily = p..'proposal-limit:'..name..':'..siteDay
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
        return withdraw(sub,name,pos)
    end
    if pos then return '!You are already a founder.' end
    required = tonumber(call('HGET',quorum,sub))
else
    return '!Unknown action.'
end
if required >= founderLimit then return '!Too many backers.' end
if tonumber(call('HGET',account,'balance')) < price then return '!Founding costs 8 streetcred.' end
if op == 'propose' and ARGV[7] and not call('SET',p..'proposed:'..ARGV[7],1,'NX','EX',3601) then
    return '!This proposal form was already used. Reload before continuing.'
end
change(p,now,name,-price,op,sub)
call('HINCRBY',account,'held',price)
local count = call('RPUSH',founders,name)
if op == 'propose' then
    call('INCR',daily)
    call('EXPIRE',daily,dailyTTL)
    call('HSET',quorum,sub,required)
    call('ZADD',pending,now,sub)
    call('HSET',account,'creator:'..sub,1)
    newVersion(sub)
elseif count-1 >= required then
    finish(sub,'opened')
    return 'open'
end
rankProposal(sub,started or now,count)
return 'pending'
