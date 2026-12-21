-- Pending founders have 8 streetcred set aside, never subject to a TTL.
-- The creator casts the first vote. The quorum counts additional backers.
local p, op, now, name, sub = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4], ARGV[5]
local call = redis.call
local pending, quorum, versions = p..'proposals', p..'quorum', p..'proposal-versions'
local cutoff = now - proposalLifetime
local price = foundingCost

-- Live proposals start less than one voting window apart. One more vote
-- always wins, with newer proposals first on ties. Keep deadlines separate.
local function rankProposal(community, started, votes)
    call('ZADD',p..'proposal-votes',votes*proposalLifetime+started,community)
end

local function newVersion(community)
    call('HSET',versions,community,call('INCR',p..'proposal-seq'))
end

local function release(member, community, reason)
    local key = p..'u:'..member
    call('HINCRBY',key,'held',-price)
    -- Opening consumes the hold. Do not charge the spendable balance twice.
    change(p,now,member,reason == 'opened' and 0 or price,reason,community)
end

-- Manual and founding subscriptions share the same bounded menu and feed.
local function subscribe(member, community)
    local key = p..'following:'..member
    if call('SCARD',key) >= 32 then
        return call('SISMEMBER',key,community) == 1
    end
    call('SADD',key,community)
    return true
end

-- A proposal has at most 101 participants. Removing it from the deadline
-- index and settling all its holds is one indivisible operation.
local function finish(community, reason)
    local key = p..'founders:'..community
    for _,member in ipairs(call('LRANGE',key,0,-1)) do
        release(member,community,reason)
        -- A full subscription list must never block the opening vote.
        if reason == 'opened' then subscribe(member,community) end
    end
    call('ZREM',pending,community)
    call('ZREM',p..'proposal-votes',community)
    call('HDEL',quorum,community)
    call('HDEL',versions,community)
    if reason ~= 'opened' then
        local creator = call('LINDEX',key,0)
        if creator then call('HDEL',p..'u:'..creator,'creator:'..community) end
        call('DEL',key)
    else
        -- Search includes empty communities. Popular still needs a recent story.
        call('ZADD',p..'subs',now,community)
        call('HINCRBY',p..'feed-revisions','sitemap',1)
        call('ZADD',p..'directory:names',0,community)
        foundingTeam(p,community)
    end
end

local function withdraw(sub, name, pos)
    local founders = p..'founders:'..sub
    if pos == 0 then
        finish(sub,'cancelled')
        return 'cancelled'
    end
    -- Preserve the order of the remaining founders, including the creator.
    local members = call('LRANGE',founders,0,-1)
    table.remove(members,pos+1)
    call('DEL',founders)
    call('RPUSH',founders,unpack(members))
    rankProposal(sub,tonumber(call('ZSCORE',pending,sub)),#members)
    release(name,sub,'withdrawn')
    newVersion(sub)
    return 'withdrawn'
end
