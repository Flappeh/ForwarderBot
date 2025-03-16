from telegram.ext import ConversationHandler, CallbackContext, CommandHandler, MessageHandler, filters
from telegram.constants import ParseMode, MessageOriginType
from telegram import Update, Bot
from forward_bot.utils.logger import LOGGER
from forward_bot import bot
from forward_bot.utils.misc import save_channel

SELECT, FILTERS, CONFIRM = range(3)

required_permissions = [
        "can_change_info",
        "can_delete_messages",
        "can_delete_stories",
        "can_edit_stories",
        "can_invite_users",
        "can_manage_chat",
        "can_manage_video_chats",
        "can_post_stories",
        "can_promote_members",
        "can_restrict_members"
    ]

CONFIRM_MESSAGE = """
Apakah data yang di input sudah benar?

Channel id / name : {}
Last Chat : {}
Filter : {}

(y/n)
"""

FILTER_MESSAGE = """
Keywords apa saja yang ingin di filter?

Mohon kirim setiap keyword dipisah dengan koma.
Contoh : keyword1, keyword2, keyword3

Jika tidak ingin menambah filter, balas dengan "none"
"""

async def channel_add_source(update: Update, context: CallbackContext) -> int:
    try:
        message = update.message
        origin = message.forward_origin
        
        origin_id = ""
        origin_last_message = 0
        
        if "t.me" not in message.text and origin == None:
            await update.message.reply_text("Mohon forward data dari *Channel*, atau kirim url group yang menjadi source", parse_mode=ParseMode.MARKDOWN_V2)
            return ConversationHandler.END
        if origin and origin.type != MessageOriginType.CHANNEL:
            await update.message.reply_text("Mohon forward data dari *Channel*, atau kirim url group yang menjadi source", parse_mode=ParseMode.MARKDOWN_V2)
            return ConversationHandler.END
        bot : Bot  = context.bot
        
        
        if "t.me" in message.text:
            url = message.text.removeprefix('https://t.me/').split('/')
            if len(url) != 2:
                await update.message.reply_text("Format url tidak dikenal, mohon coba ulang")
                return ConversationHandler.END
            origin_id = f"@{url[0]}"
            origin_last_message = url[1]
        else:
            origin_id = str(origin.chat.id)
            origin_last_message = origin.message_id
        
        try:
            chat_admins = await bot.get_chat_administrators(chat_id=origin_id)
            result = True
            not_perms = []
            for admin in chat_admins:
                if admin.user.id == bot.id:
                    for perms in required_permissions:
                        if not getattr(admin, perms, False):
                            result = False
                            not_perms.append(perms)
            if result == False:
                await update.message.reply_text("Pastikan bot memiliki setiap admin rights di dalam chat")
                return ConversationHandler.END
            
            context.user_data['channel_details'] = {
                "channel_id": origin_id,
                "last_message": origin_last_message,
                "filters": None
            }
            await update.message.reply_text(FILTER_MESSAGE)
            return FILTERS
        except:
            await update.message.reply_text("Group atau Channel tidak ditemukan, pastikan bot sudah terdaftar dan memiliki admin rights")
            return ConversationHandler.END
    except Exception as e:
        LOGGER.error(f"Error retrieving passphrase details, {e}")
        return "Error occured, please contact administrator"

async def channel_add_filter(update: Update, context: CallbackContext) -> int:
    try:
        message = update.message
        
        try:
            keywords_data = None
            if message.text.lower() != "none":
                keywords_data = message.text.replace(' ','').split(',')
                context.user_data['channel_details']['filters'] = keywords_data
            channel_data = context.user_data['channel_details']
            await update.message.reply_text(
                CONFIRM_MESSAGE.format(
                    channel_data['channel_id'], 
                    channel_data['last_message'],
                    keywords_data if keywords_data else "tanpa filter"
                    ))
            return CONFIRM
        except:
            await update.message.reply_text("Group atau Channel tidak ditemukan, pastikan bot sudah terdaftar dan memiliki admin rights")
            return ConversationHandler.END
    except Exception as e:
        LOGGER.error(f"Error retrieving passphrase details, {e}")
        return "Error occured, please contact administrator"

async def channel_confirm_source(update: Update, context: CallbackContext) -> int:
    try:
        message = update.effective_message
        confirm_message = message.text.lower()
        
        try:
            if confirm_message not in ["n","y"]:
                await update.message.reply_text("Mohon hanya reply dengan y atau n")
                return CONFIRM
            
            if confirm_message == 'n':
                await update.message.reply_text("Proses setup telah di cancel")
                return ConversationHandler.END
            
            save_channel(context.user_data['channel_details'])
            
            await update.message.reply_text("Data channel berhasil disimpan!")
            return ConversationHandler.END
            
        except:
            await update.message.reply_text("Group atau Channel tidak ditemukan, pastikan bot sudah terdaftar dan memiliki admin rights")
            return ConversationHandler.END
        
        
    
    except Exception as e:
        LOGGER.error(f"Error retrieving passphrase details, {e}")
        return "Error occured, please contact administrator"


async def add_channel_command(update: Update, context: CallbackContext) -> int:
    await update.message.reply_text("Forward message dari channel yang akan dijadikan source")
    return SELECT

async def cancel_conv(update: Update, context: CallbackContext) -> int:
    await update.message.reply_text("Jadwal telah di cancel")
    return ConversationHandler.END


conv_handler =  ConversationHandler(
        entry_points=[CommandHandler('setup', add_channel_command)],
        states={
            SELECT: [MessageHandler(filters.TEXT & ~filters.COMMAND, channel_add_source)],
            FILTERS: [MessageHandler(filters.TEXT & ~filters.COMMAND, channel_add_filter)],
            CONFIRM: [MessageHandler(filters.TEXT & ~filters.COMMAND, channel_confirm_source)],
        },
        fallbacks=[CommandHandler('cancel', cancel_conv)]
    )

bot.add_handler(conv_handler)