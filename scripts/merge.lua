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
        call('HSET',c,'parent',target)
        if oldAuthor ~= newAuthor then
            call('ZREM',p..'replies:'..oldAuthor,cid)
            if visible and call('HGET',p..'u:'..newAuthor,'created') and call('HGET',c,'author') ~= newAuthor then
                call('ZADD',p..'replies:'..newAuthor,seq,cid)
            end
        end
    end
    call('HSET',c,'root',target,'sub',sub)
    call('ZADD',to,seq,cid)
    call('ZREM',from,cid)
end
if #batch > 0 then call('HINCRBY',dst,'count',count) end
call('INCR',p..'revision')
if call('ZCARD',from) > 0 then return 'more' end
call('HSET',src,'status','merged','count',0)
call('HDEL',dst,'incoming')
call('ZREM',p..'merges',id)
return 'done'
