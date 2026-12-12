-- Pending founders have 8 streetcred set aside, never subject to a TTL.
-- The creator casts the first vote. The quorum counts additional backers.
local p, op, now, name, sub = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4], ARGV[5]
local call = redis.call
local pending, quorum, versions = p..'proposals', p..'quorum', p..'proposal-versions'
local cutoff = now - proposalLifetime
local price = 8

local function newVersion(community)
    call('HSET',versions,community,call('INCR',p..'proposal-seq'))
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
        call('ZADD',p..'directory',now,community)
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
    release(name,sub,'withdrawn')
    newVersion(sub)
    return 'withdrawn'
end
