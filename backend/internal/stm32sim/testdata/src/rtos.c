#include "stm32.h"
#include "FreeRTOS.h"
#include "task.h"
#include "queue.h"
#include <stdio.h>
QueueHandle_t q;
int _write(int f,char*s,int n){ for(int i=0;i<n;i++) USART2->DR=s[i]; return n; }
void vApplicationStackOverflowHook(TaskHandle_t t,char*n){ for(;;); }
void a(void*x){ float v=0; for(int i=0;;i++){ v+=0.5f; xQueueSend(q,&i,portMAX_DELAY); GPIOC->ODR^=1<<13; if(i==5){ printf("a v=%d\n",(int)(v*10)); } vTaskDelay(100);} }
void b(void*x){ int i; float w=1; for(;;){ xQueueReceive(q,&i,portMAX_DELAY); w*=1.5f; if(i%5==0) printf("got %d at %lu w=%d\n",i,xTaskGetTickCount(),(int)w); } }
int main(void){ RCC->PIN_EN|=PIN_BITS; PINSETUP; q=xQueueCreate(4,4); xTaskCreate(a,"a",256,0,1,0); xTaskCreate(b,"b",256,0,2,0); vTaskStartScheduler(); for(;;); }
