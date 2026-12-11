-- One bounded unit per invocation. Resume from the last committed cursor,
-- even when Redis and the body shard restart at different times.
local p, now, name = ARGV[1], tonumber(ARGV[2]), ARGV[3]
local call, job, work = redis.call, p..'erase:'..name, p..'erase-items:'..name
local id = call('ZSCORE',p..'erasing',name)
if not id then return 'done' end
-- Drain merges first. They move replies and can change their parents.
if call('ZCARD',p..'merges') > 0 then return 'wait' end
local function get(field) return tonumber(call('HGET',job,field) or 0) end
local cursor = get('cursor')
local last = get('last')
if cursor < last then
    -- Include items no longer in public indexes, former moderator actions
    -- and votes on other people's submissions. Settled totals stay intact.
    local limit = math.min(cursor+64,last)
    for n=cursor+1,limit do
        local item = p..'i:'..n
        if call('HGET',item,'author') == name then call('ZADD',work,n,n) end
        for _,field in ipairs({'checked_by','pin_by'}) do
            if call('HGET',item,field) == name then call('HDEL',item,field) end
        end
        local tag = n..':'..name
        call('ZREM',p..'due',tag)
        call('DEL',p..'undo:'..tag..':up',p..'undo:'..tag..':down',p..'grant-refund:'..tag)
        call('HDEL',item..':votes',name)
        call('HDEL',item..':reactions',name)
        call('SREM',p..'reports:'..n,name)
        call('SREM',p..'reported-version:'..n,name)
    end
    call('HSET',job,'cursor',limit)
    return 'more'
end
local nextID = call('ZRANGE',work,0,0)[1]
if nextID then return nextID end

-- Community names are never removed. Replace a name in place, retaining
-- the order and which entry was the creator.
local offset = get('subs')
if offset == 0 then call('ZREM',p..'mods:',name) end
local subs = call('ZRANGE',p..'subs',offset,offset+31)
for _,sub in ipairs(subs) do
    call('ZREM',p..'mods:'..sub,name)
    cleanBallots(p,sub,now,name)
    local key = p..'founders:'..sub
    local pos = call('LPOS',key,name)
    if pos then
        local members = call('LRANGE',key,0,-1)
        members[pos+1] = '[deleted]'
        call('DEL',key)
        call('RPUSH',key,unpack(members))
    end
end
call('HSET',job,'subs',offset+#subs)
if #subs == 32 then return 'more' end

-- No new transfer can refer to this account. Walk by member sequence,
-- so simultaneous departures cannot shift an offset past a ledger.
local members = call('ZRANGEBYSCORE',p..'members','('..get('member'),'+inf','WITHSCORES','LIMIT',0,8)
for i=1,#members,2 do
    local other = members[i]
    local key = p..'ledger:'..other
    for _,row in ipairs(call('ZRANGE',key,0,-1)) do
        local seq,kind,ref = string.match(row,'^(%d+):%d+:[%-0-9]+:%d+:([a-z]+):(.+)$')
        if (kind == 'sent' or kind == 'received') and ref == name then
            call('ZREM',key,row)
            call('ZADD',key,seq,(string.gsub(row,':[^:]+$',':[deleted]')))
        end
    end
    for day=math.floor(now/86400)-1,math.floor(now/86400) do
        call('DEL',p..'pair:'..name..':'..other..':'..day,p..'pair:'..other..':'..name..':'..day)
    end
end
if #members == 16 then
    call('HSET',job,'member',members[#members])
    return 'more'
end
local receipt = call('HGET',job,'receipt')
if receipt and receipt ~= '' then
    call('SET',p..'receipt:'..receipt,id,'XX','EX',2592000)
end
call('ZREM',p..'erasing',name)
call('DEL',job)
call('INCR',p..'revision')
return 'done'
