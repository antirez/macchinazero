-- An imported profile picture is removable even after the first reply.
-- Keep existing replies in a closed discussion, like an erased story.
local function removeDrawing(p,id,now)
    local call, item = redis.call,p..'i:'..id
    local name,sub,art = unpack(call('HMGET',item,'author','sub','drawing'))
    if not art then return end
    unlistStory(p,sub,id,now)
    if call('ZREM',p..'by:'..name,id) == 1 then
        call('ZREM',p..'by-stories:'..name,id)
        call('HINCRBY',p..'u:'..name,'accepted',-1)
        call('HINCRBY',p..'u:'..name,'stories',-1)
    end
    call('ZREM',p..'check',id)
    call('ZREM',p..'check:'..sub,id)
    call('ZREM',p..'screen',id)
    call('DEL',p..'reports:'..id,p..'reported-version:'..id,p..'reasons:'..id)
    call('HDEL',item,'author','drawing','caption','imported','review','reports')
    local replies = call('ZCARD',p..'thread:'..id) > 0
    call('HSET',item,'status',replies and 'discussion' or 'deleted')
    invalidateItem(p,sub,id,true)
end
