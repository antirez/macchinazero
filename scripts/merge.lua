-- Only a moderator can start a merge. Any worker may finish it. Each
-- batch moves at most 128 IDs and commits its progress with the changes.
local p, id = ARGV[1], ARGV[2]
local call = redis.call
local src = p..'i:'..id
if call('HGET',src,'status') ~= 'merging' then return 'done' end
local target = call('HGET',src,'into')
local dst = p..'i:'..target
if call('HGET',dst,'incoming') ~= id then return '!Merge state changed.' end

local from, to = p..'thread:'..id, p..'thread:'..target
local oldAuthor, newAuthor = call('HGET',src,'author'), call('HGET',dst,'author')
local sub = call('HGET',dst,'sub')
local batch = call('ZRANGE',from,0,127)
local count = 0
for _,cid in ipairs(batch) do
    local c = p..'i:'..cid
    local seq = call('HGET',c,'seq')
    local visible = call('HGET',c,'status') == 'live'
    if visible then count = count+1 end
    -- A comment's immutable body stays on its original range shard, even
    -- after a second merge. Only top-level replies change direct parent.
    if not call('HGET',c,'bodyroot') then call('HSET',c,'bodyroot',id) end
    if call('HGET',c,'parent') == id then
        notifySubscribers(p,'remove',id,cid)
        call('HSET',c,'parent',target)
        if call('ZREM',p..'responses:'..id,cid) == 1 and visible then
            call('ZADD',p..'responses:'..target,seq,cid)
        end
        if oldAuthor ~= newAuthor then
            call('ZREM',p..'replies:'..oldAuthor,cid)
            if visible and call('HGET',p..'u:'..newAuthor,'created') and call('HGET',c,'author') ~= newAuthor then
                call('ZADD',p..'replies:'..newAuthor,seq,cid)
            end
        end
    end
    -- Only a site founder can move a discussion across communities.
    -- Hand off pending reports in the same step as the comment.
    local oldSub = call('HGET',c,'sub')
    if oldSub ~= sub then
        call('ZREM',p..feedKey('comments',oldSub),cid)
        if visible then call('ZADD',p..feedKey('comments',sub),seq,cid) end
        local score = call('ZSCORE',p..'check',cid)
        if score then
            call('ZREM',p..'check:'..oldSub,cid)
            call('ZADD',p..'check:'..sub,score,cid)
        end
    end
    call('HSET',c,'root',target,'sub',sub)
    call('ZADD',to,seq,cid)
    call('ZREM',from,cid)
end
if #batch > 0 then call('HINCRBY',dst,'count',count) end
invalidateMerge(p,id,call('HGET',src,'sub'),target,sub)
if call('ZCARD',from) > 0 then return 'more' end
call('HSET',src,'status','merged','count',0)
call('HDEL',dst,'incoming')
call('ZREM',p..'merges',id)
return 'done'
