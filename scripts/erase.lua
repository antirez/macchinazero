-- One bounded unit per invocation. Resume from the last committed cursor,
-- even when Redis and the body shard restart at different times.
local p, now, name = ARGV[1], tonumber(ARGV[2]), ARGV[3]
local call, job, work = redis.call, p..'erase:'..name, p..'erase-items:'..name
local id = call('ZSCORE',p..'erasing',name)
if not id then return 'done' end
-- Drain merges first. They move replies and can change their parents.
if call('ZCARD',p..'merges') > 0 then return 'wait' end
local function get(field) return tonumber(call('HGET',job,field) or 0) end
local cards = call('ZRANGE',p..'cards:'..name,0,15)
if #cards > 0 then
    for _,cid in ipairs(cards) do
        local c = cardRead(p,cid)
        if c then cardErase(p,c) else call('ZREM',p..'cards:'..name,cid) end
    end
    return 'more'
end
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
        -- Other people's text stays intact. Drop the retired profile link
        -- and any saved receipt for a temporarily hidden comment.
        local mentions = call('HGET',item,'mentions')
        if mentions and string.find(' '..mentions..' ',' '..name..' ',1,true) then
            for _,field in ipairs({'mentions','hidden_mentions'}) do
                local names = ' '..(call('HGET',item,field) or '')..' '
                local rest = string.sub(string.gsub(names,' '..name..' ',' '),2,-2)
                if rest == '' then call('HDEL',item,field) else call('HSET',item,field,rest) end
            end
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
if offset == 0 then
    call('ZREM',p..'mods:',name)
    call('HDEL',p..'ballots:',name)
end
local subs = call('ZRANGE',p..'subs',offset,offset+31)
for _,sub in ipairs(subs) do
    call('ZREM',p..'mods:'..sub,name)
    call('HDEL',p..'ballots:'..sub,name)
    if call('ZREM',p..'team:'..sub,name) == 1 then
        local ballot,seq = electionKeys(p,sub)
        -- A fresh round opened after retirement already excludes this user.
        local roster = ','..(call('HGET',ballot,'roster') or '')..','
        if string.find(roster,','..name..',',1,true) then
            closeElection(p,sub)
            call('INCR',seq)
        end
        call('HINCRBY',p..'mod-versions',sub,1)
        adminBallots(p,sub,now,teamSignature(p,sub),true)
    end
    local key = p..'founders:'..sub
    local pos = call('LPOS',key,name)
    if pos then
        call('LSET',key,pos,'[deleted]')
    end
end
call('HSET',job,'subs',offset+#subs)
if #subs == 32 then return 'more' end

-- No new transfer can refer to this account. Walk by member sequence,
-- so simultaneous departures cannot shift an offset past a ledger.
local members = call('ZRANGEBYSCORE',p..'members','('..get('member'),'+inf','WITHSCORES','LIMIT',0,8)
local budget = 1000
for i=1,#members,2 do
    local other = members[i]
    local key = p..'transactions:'..other
    -- Finish each list in a single batch so new payments cannot
    -- shift a transfer past a saved position between calls.
    local count = call('LLEN',key)
    if count > budget and i > 1 then
        call('HSET',job,'member',members[i-1])
        return 'more'
    end
    if call('SREM',p..'chat-muted:'..other,name)==1 then
        call('HINCRBY',p..'u:'..other,'chat-mute-rev',1)
    end
    budget = budget - count
    local rows = call('LRANGE',key,0,-1)
    for j,row in ipairs(rows) do
        local kind,ref = string.match(row,'^%d+:%d+:[%-0-9]+:%d+:([a-z]+):(.+)$')
        if (kind == 'sent' or kind == 'received') and ref == name then
            call('LSET',key,j-1,(string.gsub(row,':[^:]+$',':[deleted]')))
        end
    end
    for day=siteDay-3,siteDay do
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
call('DEL',job,p..'chat-pass:'..name)
-- Retirement invalidated all bylines. Each item was invalidated when
-- it was erased, and completing the private receipt changes no page.
return 'done'
