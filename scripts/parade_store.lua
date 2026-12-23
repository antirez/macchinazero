local function publishDrawing(p,name,now,art,caption,imported)
    local call = redis.call
    local id = tostring(call('INCR',p..'seq'))
    local item = p..'i:'..id
    call('HSET',item,'drawing',art,'caption',caption)
    if imported then call('HSET',item,'imported',1) end
    publishItem(p,id,id,'0','_parade',name,tonumber(now))
    call('HSET',p..'u:'..name,'avatar_story',id)
end
